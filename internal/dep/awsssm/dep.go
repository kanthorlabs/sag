package awsssm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awsssmsdk "github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/dep/ssm"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type channelRef struct {
	conn net.Conn
}

type ssoExpiredError struct {
	msg string
}

func (e *ssoExpiredError) Error() string { return e.msg }
func (e *ssoExpiredError) Unwrap() error { return awssso.ErrSSOExpired }

func wrapSSOExpired(name string) error {
	return &ssoExpiredError{msg: fmt.Sprintf("aws sso session expired; run sag dependency refresh %s", name)}
}

type Dep struct {
	name      string
	target    string
	region    string
	document  string
	provider  *awssso.Provider
	scrubFn   func(string)
	starterFn func(key, sec, tok string) ssm.SessionStarter

	mu     sync.Mutex
	closed bool
	lastCh *channelRef
}

func newDep(cfg core.DependencyConfig) (*Dep, error) {
	name, _ := cfg["name"].(string)
	target, _ := cfg["target"].(string)
	region, _ := cfg["region"].(string)
	document, _ := cfg["document"].(string)
	if document == "" {
		document = "AWS-StartPortForwardingSessionToRemoteHost"
	}
	ssoSec, ok := cfg["ssoSecret"].(awssso.SSOSecret)
	if !ok {
		return nil, fmt.Errorf("aws-ssm: ssoSecret missing or wrong type in config")
	}

	var endpts awssso.SSOEndpointOptions
	if e, ok := cfg["ssoEndpoints"].(awssso.SSOEndpointOptions); ok {
		endpts = e
	}

	scrubFn, _ := cfg["scrubFn"].(func(string))
	if scrubFn == nil {
		scrubFn = func(string) {}
	}

	starterFn, _ := cfg["starterFn"].(func(key, sec, tok string) ssm.SessionStarter)

	provider := awssso.NewProvider(ssoSec, scrubFn, endpts)

	return &Dep{
		name:      name,
		target:    target,
		region:    region,
		document:  document,
		provider:  provider,
		scrubFn:   scrubFn,
		starterFn: starterFn,
	}, nil
}

func (d *Dep) Kind() string { return Kind }

func (d *Dep) Start(ctx context.Context) error {
	_, _, _, err := d.provider.GetRoleCredentials(ctx)
	if err != nil {
		if errors.Is(err, awssso.ErrSSOExpired) {
			return wrapSSOExpired(d.name)
		}
		return fmt.Errorf("aws-ssm: start: %w", err)
	}
	return nil
}

func (d *Dep) Health(ctx context.Context) error {
	d.mu.Lock()
	ch := d.lastCh
	d.mu.Unlock()

	if ch != nil {
		hCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if tc, ok := ch.conn.(interface {
			Ping(context.Context) error
		}); ok {
			if err := tc.Ping(hCtx); err == nil {
				return nil
			}
		}
	}

	_, _, _, err := d.provider.GetRoleCredentials(ctx)
	if err != nil {
		if errors.Is(err, awssso.ErrSSOExpired) {
			return wrapSSOExpired(d.name)
		}
		return err
	}
	return nil
}

func (d *Dep) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	if d.lastCh != nil {
		_ = d.lastCh.conn.Close()
		d.lastCh = nil
	}
}

func (d *Dep) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	key, sec, tok, err := d.provider.GetRoleCredentials(ctx)
	if err != nil {
		if errors.Is(err, awssso.ErrSSOExpired) {
			return nil, fmt.Errorf("aws sso session expired; run sag dependency refresh %s", d.name)
		}
		return nil, fmt.Errorf("aws-ssm: credentials: %w", err)
	}

	var starter ssm.SessionStarter
	if d.starterFn != nil {
		starter = d.starterFn(key, sec, tok)
	} else {
		starter = buildSSMClient(d.region, key, sec, tok)
	}
	dialer := ssm.NewDialer(starter, d.target, d.document, d.scrubFn)

	conn, err := dialer.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}

	d.mu.Lock()
	d.lastCh = &channelRef{conn: conn}
	d.mu.Unlock()

	return conn, nil
}

func (d *Dep) IdentityKey() [4]string {
	return d.provider.IdentityKey()
}

func (d *Dep) ReplaceSecret(sec awssso.SSOSecret) {
	d.provider.ReplaceSecret(sec, d.scrubFn)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = false
}

func (d *Dep) Deadlines() awssso.Deadlines {
	return d.provider.Deadlines()
}

func (d *Dep) SetTokenObserver(fn func(awssso.SSOSecret)) {
	d.provider.SetTokenObserver(fn)
}

func (d *Dep) Renew(ctx context.Context, force bool) (bool, error) {
	return d.provider.Renew(ctx, force)
}

func (d *Dep) Document() awssso.SSOSecret {
	return d.provider.Document()
}

func buildSSMClient(region, accessKeyId, secretKey, sessionToken string) *awsssmsdk.Client {
	opts := awsssmsdk.Options{
		Region: region,
		Credentials: credentials.NewStaticCredentialsProvider(
			accessKeyId, secretKey, sessionToken,
		),
	}
	if ep := os.Getenv("AWS_ENDPOINT_URL_SSM"); ep != "" {
		opts.BaseEndpoint = aws.String(ep)
	}
	return awsssmsdk.New(opts)
}
