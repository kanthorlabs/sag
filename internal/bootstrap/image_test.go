package bootstrap

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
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

func TestStepImageUsesInstanceImageFromConfig(t *testing.T) {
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

	s := &State{Out: stepline.New(io.Discard), Instance: instance.Names{Image: "localhost/sag:devx-e2e"}}
	s.Paths.Cfg = cfgDir

	if err := deps.stepImage(context.Background(), s); err != nil {
		t.Fatalf("stepImage: %v", err)
	}
	if usedRef != "localhost/sag:devx-e2e" {
		t.Errorf("stepImage used ref %q; want localhost/sag:devx-e2e", usedRef)
	}
}
