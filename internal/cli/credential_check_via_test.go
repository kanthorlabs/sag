package cli

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret"
)

const checkFakeDepKind = "cli-check-fake"

func init() {
	core.RegisterDep(checkFakeDepFactory{})
}

type checkFakeDepFactory struct{}

func (checkFakeDepFactory) Kind() string { return checkFakeDepKind }

func (checkFakeDepFactory) Open(_ core.DependencyConfig, _ core.DialFunc) (core.Dependency, error) {
	return &checkFakeDep{}, nil
}

type checkFakeDep struct {
	mu        sync.Mutex
	dialCalls int
}

func (d *checkFakeDep) Kind() string { return checkFakeDepKind }

func (d *checkFakeDep) Start(_ context.Context) error { return nil }

func (d *checkFakeDep) Health(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func (d *checkFakeDep) Stop() {}

func (d *checkFakeDep) DialContext(_ context.Context, network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.dialCalls++
	d.mu.Unlock()
	c1, c2 := net.Pipe()
	go c2.Close()
	return c1, nil
}

func (d *checkFakeDep) getDialCalls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dialCalls
}

const checkViaTestSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  fake-dep:
    kind: cli-check-fake
    target: i-0000
    region: us-east-1
    profile: p
`

func setupCheckViaPaths(t *testing.T) (savedPaths Paths) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "sag.yaml")
	if err := os.WriteFile(cfgPath, []byte(checkViaTestSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	secretsDir := t.TempDir()
	savedPaths = paths
	paths = Paths{
		Config:    cfgPath,
		Secrets:   secretsDir,
		SecretUID: 0,
		State:     t.TempDir(),
	}
	t.Cleanup(func() { paths = savedPaths })
	return savedPaths
}

func TestCredentialCheckViaDialsThroughDep(t *testing.T) {
	setupCheckViaPaths(t)

	var gotDial func(context.Context, string, string) (net.Conn, error)

	saved := runCredentialCheck
	t.Cleanup(func() { runCredentialCheck = saved })
	runCredentialCheck = func(_ context.Context, cfg core.ResourceConfig, _ secret.Credential) error {
		gotDial = cfg.Dial
		if cfg.Dial != nil {
			_, _ = cfg.Dial(context.Background(), "tcp", "db:5432")
		}
		return nil
	}

	std, _, _ := checkIO()
	std.In = strings.NewReader(`{"value":"testpass"}`)

	code := credentialCheck([]string{"--kind", checkFakeDepKind, "--tls", "disable", "--via", "fake-dep"}, std)
	if code != ExitOK {
		t.Fatalf("credentialCheck exit %d; want %d", code, ExitOK)
	}
	if gotDial == nil {
		t.Fatal("cfg.Dial is nil; the check did not route through the dependency")
	}
}

func TestCredentialCheckWithoutViaDialIsNil(t *testing.T) {
	setupCheckViaPaths(t)

	var gotDial func(context.Context, string, string) (net.Conn, error)

	saved := runCredentialCheck
	t.Cleanup(func() { runCredentialCheck = saved })
	runCredentialCheck = func(_ context.Context, cfg core.ResourceConfig, _ secret.Credential) error {
		gotDial = cfg.Dial
		return nil
	}

	std, _, _ := checkIO()
	std.In = strings.NewReader(`{"value":"testpass"}`)

	code := credentialCheck([]string{"--kind", checkFakeDepKind, "--tls", "disable"}, std)
	if code != ExitOK {
		t.Fatalf("credentialCheck exit %d; want %d", code, ExitOK)
	}
	if gotDial != nil {
		t.Fatal("cfg.Dial is non-nil without --via; direct dial path is bypassed")
	}
}

func TestCredentialCheckViaUnknownDepFails(t *testing.T) {
	setupCheckViaPaths(t)

	std, _, errOut := checkIO()
	std.In = strings.NewReader(`{"value":"testpass"}`)

	code := credentialCheck([]string{"--kind", checkFakeDepKind, "--tls", "disable", "--via", "no-such-dep"}, std)
	if code == ExitOK {
		t.Fatal("credentialCheck should fail with unknown --via dep; got ExitOK")
	}
	if !strings.Contains(errOut.String(), "dependency no-such-dep: not found") {
		t.Errorf("error output = %q; want 'dependency no-such-dep: not found'", errOut.String())
	}
}
