package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"net"
	"os"
	"sync"
	"testing"

	"github.com/kanthorlabs/sag/internal/core"
)

const cliB2TestDepKind = "cli-b2-test-dep"

type cliB2Dep struct {
	mu        sync.Mutex
	dialCalls int
}

func (d *cliB2Dep) Kind() string { return cliB2TestDepKind }

func (d *cliB2Dep) Start(_ context.Context) error { return nil }

func (d *cliB2Dep) Health(_ context.Context) error { return nil }

func (d *cliB2Dep) Stop() {}

func (d *cliB2Dep) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	d.mu.Lock()
	d.dialCalls++
	d.mu.Unlock()
	c1, _ := net.Pipe()
	return c1, nil
}

func (d *cliB2Dep) getDialCalls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dialCalls
}

var cliB2DepInstance = &cliB2Dep{}

type cliB2DepFactory struct{}

func (cliB2DepFactory) Kind() string { return cliB2TestDepKind }

func (cliB2DepFactory) Open(_ core.DependencyConfig, _ core.DialFunc) (core.Dependency, error) {
	cliB2DepInstance = &cliB2Dep{}
	return cliB2DepInstance, nil
}

func init() {
	core.RegisterDep(cliB2DepFactory{})
}

func TestDPAC_B2a_CLIDialRoutesThroughDep(t *testing.T) {
	secrets := t.TempDir()
	writeSecret(t, secrets, "sag-partner-ledger", []byte("postgres://u:p@db.example.net:5432/ledger"))
	writeSecret(t, secrets, "sag-master-key", []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))))
	state := t.TempDir()
	setConfigCheckPaths(t, Paths{Config: configFixture("b2-cli-via"), Secrets: secrets, SecretUID: os.Getuid(), State: state})

	target, err := loadResource("partner-ledger")
	if err != nil {
		t.Fatalf("loadResource: %v", err)
	}
	if target.Closer != nil {
		defer target.Closer()
	}

	if target.Config.Dial == nil {
		t.Fatal("Dial not set on ResourceConfig for resource with via")
	}

	conn, err := target.Config.Dial(context.Background(), "tcp", "db.example.net:5432")
	if err != nil {
		t.Fatalf("Dial returned error: %v", err)
	}
	conn.Close()

	if cliB2DepInstance.getDialCalls() != 1 {
		t.Fatalf("dep DialContext called %d times; want 1", cliB2DepInstance.getDialCalls())
	}
}
