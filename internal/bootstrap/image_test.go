package bootstrap

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

func TestStepImageUsesDefaultRefWhenNoConfig(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "sag")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var usedRef string
	deps := baseDeps(dir)
	deps.ImageEnsure = func(_ context.Context, _ podman.Command, ref string, _ stepline.Writer) (bool, error) {
		usedRef = ref
		return false, nil
	}

	s := &State{Out: stepline.New(io.Discard)}
	s.Paths.Cfg = cfgDir

	if err := deps.stepImage(context.Background(), s); err != nil {
		t.Fatalf("stepImage: %v", err)
	}
	if usedRef != "docker.io/kanthorlabs/sag:main" {
		t.Errorf("stepImage used ref %q; want docker.io/kanthorlabs/sag:main", usedRef)
	}
	if s.Instance.Image != "" {
		t.Errorf("s.Instance.Image = %q; want empty", s.Instance.Image)
	}
}

const instanceImageSAGYAML = "version: 1\nserver:\n  tls_cert: secret:sag-tls-cert\n  tls_key: secret:sag-tls-key\ninstance:\n  image: localhost/sag:devx-e2e\n"

func TestStepImageUsesInstanceImageFromConfig(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "sag")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(instanceImageSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	var usedRef string
	deps := baseDeps(dir)
	deps.ImageEnsure = func(_ context.Context, _ podman.Command, ref string, _ stepline.Writer) (bool, error) {
		usedRef = ref
		return false, nil
	}

	s := &State{Out: stepline.New(io.Discard)}
	s.Paths.Cfg = cfgDir

	if err := deps.stepImage(context.Background(), s); err != nil {
		t.Fatalf("stepImage: %v", err)
	}
	if usedRef != "localhost/sag:devx-e2e" {
		t.Errorf("stepImage used ref %q; want localhost/sag:devx-e2e", usedRef)
	}
	if s.Instance.Image != "localhost/sag:devx-e2e" {
		t.Errorf("s.Instance.Image = %q; want localhost/sag:devx-e2e", s.Instance.Image)
	}
}
