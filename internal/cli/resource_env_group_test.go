package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/daemon"
	"github.com/kanthorlabs/sag/internal/secret"
)

func TestPodmanGroupedRefResolvesKey(t *testing.T) {
	dir := t.TempDir()
	writeSecret(t, dir, "sag-master-key", []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	blob, _ := json.Marshal(map[string]string{"orders.conn": "pgconn-grp-7x3q"})
	writeSecret(t, dir, "sag-shared", blob)
	writeSecret(t, dir, "sag-tls-cert", []byte("x"))
	writeSecret(t, dir, "sag-tls-key", []byte("x"))
	setConfigCheckPaths(t, Paths{Config: configFixture("podman-group"), Secrets: dir, SecretUID: os.Getuid()})

	target, err := loadResource("orders")
	if err != nil {
		t.Fatalf("loadResource: %v", err)
	}
	if name := target.Cred.Name(); name != "sag-shared#orders.conn" {
		t.Errorf("credential name = %q; want %q", name, "sag-shared#orders.conn")
	}
}

func TestPodmanGroupedRefAbsentKeyErrors(t *testing.T) {
	dir := t.TempDir()
	writeSecret(t, dir, "sag-master-key", []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	blob, _ := json.Marshal(map[string]string{"other.conn": "pgconn-grp-other"})
	writeSecret(t, dir, "sag-shared", blob)
	writeSecret(t, dir, "sag-tls-cert", []byte("x"))
	writeSecret(t, dir, "sag-tls-key", []byte("x"))
	setConfigCheckPaths(t, Paths{Config: configFixture("podman-group"), Secrets: dir, SecretUID: os.Getuid()})

	_, err := loadResource("orders")
	if err == nil {
		t.Fatal("loadResource: expected error for absent key, got nil")
	}
	if !strings.Contains(err.Error(), "key orders.conn not found") {
		t.Errorf("error = %q; want it to contain %q", err.Error(), "key orders.conn not found")
	}
}

type mapLoader map[string]string

func (l mapLoader) Load(_ context.Context, name string) (secret.Credential, error) {
	val, ok := l[name]
	if !ok {
		return secret.Credential{}, secret.ErrNotFound
	}
	return secret.NewCredential(name, []byte(val)), nil
}

func TestAWSGroupedRefResolvesKey(t *testing.T) {
	dir := t.TempDir()
	writeSecret(t, dir, "sag-master-key", []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	writeSecret(t, dir, "sag-tls-cert", []byte("x"))
	writeSecret(t, dir, "sag-tls-key", []byte("x"))
	writeSecret(t, dir, "sag-aws-creds", []byte("aws_access_key_id = test\n"))
	setConfigCheckPaths(t, Paths{Config: configFixture("aws-group"), Secrets: dir, SecretUID: os.Getuid()})

	blob, _ := json.Marshal(map[string]string{"orders.conn": "pgconn-aws-grp-9k4r"})
	fake := mapLoader{"sag/team": string(blob)}
	saved := newAWSBackend
	t.Cleanup(func() { newAWSBackend = saved })
	newAWSBackend = func(_ context.Context, _, _ string) (daemon.AWSLoader, error) {
		return fake, nil
	}

	target, err := loadResource("orders")
	if err != nil {
		t.Fatalf("loadResource: %v", err)
	}
	if name := target.Cred.Name(); name != "sag/team#orders.conn" {
		t.Errorf("credential name = %q; want %q", name, "sag/team#orders.conn")
	}
}

func TestAWSGroupedRefAbsentKeyErrors(t *testing.T) {
	dir := t.TempDir()
	writeSecret(t, dir, "sag-master-key", []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))))
	writeSecret(t, dir, "sag-tls-cert", []byte("x"))
	writeSecret(t, dir, "sag-tls-key", []byte("x"))
	writeSecret(t, dir, "sag-aws-creds", []byte("aws_access_key_id = test\n"))
	setConfigCheckPaths(t, Paths{Config: configFixture("aws-group"), Secrets: dir, SecretUID: os.Getuid()})

	blob, _ := json.Marshal(map[string]string{"other.conn": "pgconn-aws-grp-other"})
	fake := mapLoader{"sag/team": string(blob)}
	saved := newAWSBackend
	t.Cleanup(func() { newAWSBackend = saved })
	newAWSBackend = func(_ context.Context, _, _ string) (daemon.AWSLoader, error) {
		return fake, nil
	}

	_, err := loadResource("orders")
	if err == nil {
		t.Fatal("loadResource: expected error for absent key, got nil")
	}
	if !strings.Contains(err.Error(), "key orders.conn not found") {
		t.Errorf("error = %q; want it to contain %q", err.Error(), "key orders.conn not found")
	}
}
