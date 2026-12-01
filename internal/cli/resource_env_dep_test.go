package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/daemon"
	"github.com/kanthorlabs/sag/internal/instance"
)

const testDepDialKind = "cli-b2-test-dep"

type testDialDep struct {
	mu        sync.Mutex
	dialCalls int
}

func (d *testDialDep) Kind() string { return testDepDialKind }

func (d *testDialDep) Start(_ context.Context) error { return nil }

func (d *testDialDep) Health(_ context.Context) error { return nil }

func (d *testDialDep) Stop() {}

func (d *testDialDep) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	d.mu.Lock()
	d.dialCalls++
	d.mu.Unlock()
	c1, _ := net.Pipe()
	return c1, nil
}

func (d *testDialDep) getDialCalls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dialCalls
}

var testDialDepInstance = &testDialDep{}

type testDialDepFactory struct{}

func (testDialDepFactory) Kind() string { return testDepDialKind }

func (testDialDepFactory) Open(_ core.DependencyConfig, _ core.DialFunc) (core.Dependency, error) {
	testDialDepInstance = &testDialDep{}
	return testDialDepInstance, nil
}

func init() {
	core.RegisterDep(testDialDepFactory{})
}

func TestCLIDialRoutesThroughDep(t *testing.T) {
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

	if testDialDepInstance.getDialCalls() != 1 {
		t.Fatalf("dep DialContext called %d times; want 1", testDialDepInstance.getDialCalls())
	}
}

func TestLoadResourceLoadsDependencySSOSecret(t *testing.T) {
	secrets := t.TempDir()
	writeSecret(t, secrets, "sag-partner-ledger", []byte("postgres://reader@db.example.net:5432/ledger"))
	writeSecret(t, secrets, "sag-master-key", []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))))
	setConfigCheckPaths(t, Paths{Config: configFixture("cli-via-aws-ssm"), Secrets: secrets, SecretUID: os.Getuid(), State: t.TempDir()})

	_, err := loadResource("partner-ledger")
	if err == nil {
		t.Fatal("loadResource without the dependency sso secret succeeded")
	}
	if !strings.Contains(err.Error(), daemon.DependencySecretName(instance.Default(), "bastion")) {
		t.Fatalf("err = %v; want an error that names the dependency sso secret", err)
	}
}
