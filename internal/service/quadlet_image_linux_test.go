//go:build linux

package service

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestStartQuadletUsesReleaseImage(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir)
	home := t.TempDir()
	cfg := Config{Podman: nopRunner{}, CfgDir: dir, UID: "1000", Home: home, Image: "localhost/sag:release"}

	var out strings.Builder
	if err := start(context.Background(), cfg, testLinuxDeps(newFakeSC()), writerOf(&out)); err != nil {
		t.Fatal(err)
	}
	assertQuadletImage(t, home, "localhost/sag:release")
}

func TestAutostartQuadletUsesReleaseImage(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir)
	home := t.TempDir()
	cfg := Config{Podman: nopRunner{}, CfgDir: dir, UID: "1000", Home: home, Image: "localhost/sag:release"}

	var out strings.Builder
	if _, err := applyAutostart(context.Background(), cfg, true, testLinuxDeps(newFakeSC()), writerOf(&out)); err != nil {
		t.Fatal(err)
	}
	assertQuadletImage(t, home, "localhost/sag:release")
}

func assertQuadletImage(t *testing.T, home, want string) {
	t.Helper()
	content, err := os.ReadFile(quadletPath(home, instance.Default()))
	if err != nil {
		t.Fatalf("read quadlet: %v", err)
	}
	if !strings.Contains(string(content), "\nImage="+want+"\n") {
		t.Fatalf("Quadlet lacks Image=%s:\n%s", want, content)
	}
}
