package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	awsssm "github.com/aws/aws-sdk-go-v2/service/ssm"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/dep/ssm"
	"github.com/kanthorlabs/sag/internal/dep/ssm/ssmfake"
	"github.com/kanthorlabs/sag/internal/secret"
)

type silentStarter struct {
	url string
}

func (s *silentStarter) StartSession(_ context.Context, _ *awsssm.StartSessionInput, _ ...func(*awsssm.Options)) (*awsssm.StartSessionOutput, error) {
	token := "check-dep-token"
	return &awsssm.StartSessionOutput{StreamUrl: &s.url, TokenValue: &token}, nil
}

func TestCheckCredentialThroughSilentTunnelHonorsConnectTimeout(t *testing.T) {
	agent := ssmfake.NewAgent(ssmfake.AgentConfig{OnData: func([]byte) []byte { return nil }})
	srv := agent.Start()
	t.Cleanup(srv.Close)

	starter := &silentStarter{url: "ws" + strings.TrimPrefix(srv.URL, "http")}
	dialer := ssm.NewDialer(starter, "i-check", "", nil)
	cfg := core.ResourceConfig{
		Name:           "check-dep",
		Kind:           Kind,
		TLS:            core.TLSDisable,
		PoolSize:       1,
		ConnectTimeout: 500 * time.Millisecond,
		Dial:           dialer.DialContext,
	}
	cred := secret.NewCredential("check-dep", []byte("postgres://sag@db.vpc-only.invalid:5432/app"))

	done := make(chan error, 1)
	go func() { done <- Adapter{}.CheckCredential(context.Background(), cfg, cred) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("CheckCredential returned nil through a tunnel that never answers")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CheckCredential did not return within 5 s; connect_timeout 500 ms is not enforced through the tunnel")
	}
}
