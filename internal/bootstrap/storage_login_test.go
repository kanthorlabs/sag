package bootstrap

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const storageLoginSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    profile: myprofile
    region: us-east-1
`

const fakePodmanScript = `#!/bin/sh
echo 'no secret with name sag-storage-aws.sso' >&2
exit 125
`

func TestBootstrapStorageLoginNoTerminal(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "sag")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(storageLoginSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	fakePodman := filepath.Join(dir, "podman")
	if err := os.WriteFile(fakePodman, []byte(fakePodmanScript), 0o700); err != nil {
		t.Fatal(err)
	}

	deps := baseDeps(dir)
	deps.Out = stepline.New(io.Discard)
	deps.SAGYAMLCreate = func(_ string) (bool, error) { return false, nil }
	deps.HasTerminal = func() bool { return false }
	deps.PodmanCmd = func(_ string) podman.Command { return podman.Runner{Path: fakePodman} }

	err := Run(context.Background(), Flags{Autostart: "yes"}, deps)
	if !errors.Is(err, credential.ErrStorageNoTerminal) {
		t.Fatalf("Run = %v; want credential.ErrStorageNoTerminal", err)
	}
}

const instanceSecretPodmanScript = `#!/bin/sh
if [ "$1 $2 $3" = "secret inspect sag-e2e-storage-aws.sso" ]; then
  echo '[{"Spec":{"Name":"sag-e2e-storage-aws.sso"}}]'
  exit 0
fi
echo "no secret with name $3" >&2
exit 125
`

func TestBootstrapStorageLoginChecksInstanceSecret(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "sag-e2e")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	yaml := storageLoginSAGYAML + "instance:\n  name: sag-e2e\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	fakePodman := filepath.Join(dir, "podman")
	if err := os.WriteFile(fakePodman, []byte(instanceSecretPodmanScript), 0o700); err != nil {
		t.Fatal(err)
	}

	deps := baseDeps(dir)
	deps.HasTerminal = func() bool { return false }
	deps.PodmanCmd = func(_ string) podman.Command { return podman.Runner{Path: fakePodman} }

	s := &State{Out: stepline.New(io.Discard), PodmanPath: fakePodman}
	s.Paths.Cfg = cfgDir
	if err := deps.stepStorageLogin(context.Background(), s); err != nil {
		t.Fatalf("stepStorageLogin with sag-e2e-storage-aws.sso present = %v; want nil", err)
	}
}
