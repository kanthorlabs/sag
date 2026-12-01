package daemon

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/inventory"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
)

const ssoExpiredConfig = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-cred
resources:
  podman-res:
    kind: daemon-fake
    connection: secret:sag-podman-res
    agents: [skeleton]
  aws-res:
    kind: daemon-fake
    connection: aws-sm:sag/remote/conn
    agents: [skeleton]
`

type ssoExpiredAWSLoader struct{}

func (l ssoExpiredAWSLoader) Load(_ context.Context, _ string) (secret.Credential, error) {
	return secret.Credential{}, ErrStorageSSOExpired
}

func TestDaemonStorageExpiredSSOServesAvailableResources(t *testing.T) {
	fake := resetFake(t)

	parsed, err := config.Parse([]byte(ssoExpiredConfig))
	if err != nil {
		t.Fatal(err)
	}

	creds := map[string]secret.Credential{
		"sag-aws-cred":   secret.NewCredential("sag-aws-cred", []byte("aws-cred-4p7x")),
		"sag-podman-res": secret.NewCredential("sag-podman-res", []byte("podman-conn-8m1d")),
	}

	loader := ssoExpiredAWSLoader{}
	inv := inventory.New()
	sched := &fakeScheduler{}
	logBuf := &strings.Builder{}
	log := slog.New(slog.NewJSONHandler(logBuf, nil))

	_, err = openResources(context.Background(), log, parsed, creds, loader, scrub.New(nil), inv, fakeApprovals{}, nil, sched, nil)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}

	if fake.opened != 1 {
		t.Fatalf("adapter.Open calls = %d; want 1 for podman-res", fake.opened)
	}
	if err := inv.SetStatus("podman-res", inventory.StatusServed); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.Lookup("skeleton", "podman-res"); err != nil {
		t.Fatalf("podman-res lookup: %v", err)
	}

	if len(sched.unopened) != 1 || sched.unopened[0].name != "aws-res" {
		t.Fatalf("expected 1 immediate opener for aws-res; got %#v", sched.unopened)
	}
	_, openErr := sched.unopened[0].open(context.Background())
	if !errors.Is(openErr, ErrStorageSSOExpired) {
		t.Fatalf("open = %v; want ErrStorageSSOExpired", openErr)
	}

	_, lookupErr := inv.Lookup("skeleton", "aws-res")
	var ce *core.Error
	if !errors.As(lookupErr, &ce) || ce.Code != core.CodeResourceUnavailable {
		t.Fatalf("aws-res = %v; want resource_unavailable", lookupErr)
	}

	logText := logBuf.String()
	want := "aws sso session expired; run sag storage login"
	if count := strings.Count(logText, want); count != 1 {
		t.Fatalf("log has %q %d times; want exactly 1\nlog: %s", want, count, logText)
	}
}
