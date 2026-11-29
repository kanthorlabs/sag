package ssm

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"

	awsssm "github.com/aws/aws-sdk-go-v2/service/ssm"
)

type SessionStarter interface {
	StartSession(ctx context.Context, params *awsssm.StartSessionInput, optFns ...func(*awsssm.Options)) (*awsssm.StartSessionOutput, error)
}

type ScrubFunc func(value string)

type Dialer struct {
	starter  SessionStarter
	target   string
	document string
	scrub    ScrubFunc
	opts     channelOpts
}

func NewDialer(starter SessionStarter, target, document string, scrub ScrubFunc, options ...DialerOption) *Dialer {
	if document == "" {
		document = "AWS-StartPortForwardingSessionToRemoteHost"
	}
	if scrub == nil {
		scrub = func(string) {}
	}
	var opts channelOpts
	for _, o := range options {
		o(&opts)
	}
	return &Dialer{
		starter:  starter,
		target:   target,
		document: document,
		scrub:    scrub,
		opts:     opts,
	}
}

func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := parseAddr(addr)
	if err != nil {
		return nil, fmt.Errorf("ssm: invalid dial address %q: %w", addr, err)
	}

	out, err := d.starter.StartSession(ctx, &awsssm.StartSessionInput{
		Target:       &d.target,
		DocumentName: &d.document,
		Parameters: map[string][]string{
			"host":       {host},
			"portNumber": {port},
		},
	})
	if err != nil {
		return nil, mapStartSessionError(err, d.target)
	}
	if out.StreamUrl == nil || out.TokenValue == nil {
		return nil, fmt.Errorf("aws ssm: start session failed")
	}

	tokenValue := *out.TokenValue
	streamURL := *out.StreamUrl

	d.scrub(tokenValue)
	if u, err := url.Parse(streamURL); err == nil {
		if tok := u.Query().Get("token"); tok != "" {
			d.scrub(tok)
		}
	}

	conn, err := openChannel(ctx, streamURL, tokenValue, host, port, d.opts)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

func parseAddr(addr string) (host, port string, err error) {
	h, p, e := net.SplitHostPort(addr)
	if e != nil {
		return "", "", e
	}
	return h, p, nil
}

func mapStartSessionError(err error, target string) error {
	msg := err.Error()
	if strings.Contains(msg, "403") || strings.Contains(msg, "401") ||
		strings.Contains(msg, "AccessDeniedException") || strings.Contains(msg, "UnauthorizedException") {
		return fmt.Errorf("aws ssm: access denied; check IAM policy for ssm:StartSession on %s", target)
	}
	return fmt.Errorf("aws ssm: start session failed")
}
