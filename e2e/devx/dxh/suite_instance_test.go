package dxh_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/instance"
)

func TestFindFreePort(t *testing.T) {
	port, err := dxh.FindFreePort()
	if err != nil {
		t.Fatalf("FindFreePort: %v", err)
	}
	if port <= 0 || port > 65535 {
		t.Errorf("FindFreePort = %d; want 1-65535", port)
	}
}

func TestFindFreePortTwice(t *testing.T) {
	p1, err := dxh.FindFreePort()
	if err != nil {
		t.Fatalf("first FindFreePort: %v", err)
	}
	p2, err := dxh.FindFreePort()
	if err != nil {
		t.Fatalf("second FindFreePort: %v", err)
	}
	if p1 <= 0 || p2 <= 0 {
		t.Errorf("FindFreePort returned invalid port: %d, %d", p1, p2)
	}
}

func TestWriteSuiteConfig(t *testing.T) {
	dir := t.TempDir()
	names := instance.Names{Name: "sag-e2e", Port: 19443, Image: dxh.TestImage}
	if err := dxh.WriteSuiteConfig(dir, names); err != nil {
		t.Fatalf("WriteSuiteConfig: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if err != nil {
		t.Fatalf("read sag.yaml: %v", err)
	}
	content := string(data)
	for _, want := range []string{"version: 1\n", "  listen: 0.0.0.0:8443\n", "  name: sag-e2e\n", "  port: 19443\n", "sag-e2e-tls-cert", "sag-e2e-tls-key", "  image: " + dxh.TestImage + "\n", "auth:\n", "resources: {}\n"} {
		if !strings.Contains(content, want) {
			t.Errorf("sag.yaml missing %q; got:\n%s", want, content)
		}
	}
}

func TestWriteSuiteConfigCreatesDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub", "config")
	names := instance.Names{Name: "sag-e2e", Port: 19443}
	if err := dxh.WriteSuiteConfig(dir, names); err != nil {
		t.Fatalf("WriteSuiteConfig in new dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sag.yaml")); err != nil {
		t.Errorf("sag.yaml not created: %v", err)
	}
}

func TestSuiteNamesRoundTrip(t *testing.T) {
	orig := dxh.SuiteNames()
	defer dxh.SetSuiteNames(orig)

	if !dxh.SuiteNames().IsDefault() {
		t.Error("initial SuiteNames is not default")
	}

	e2e := instance.Names{Name: "sag-e2e", Port: 19443}
	dxh.SetSuiteNames(e2e)
	if dxh.SuiteNames().Name != "sag-e2e" {
		t.Errorf("after SetSuiteNames: got %q, want sag-e2e", dxh.SuiteNames().Name)
	}
	if dxh.SuiteNames().Port != 19443 {
		t.Errorf("after SetSuiteNames: port = %d, want 19443", dxh.SuiteNames().Port)
	}
}

func TestWriteSuiteConfigLoadable(t *testing.T) {
	dir := t.TempDir()
	names := instance.Names{Name: "sag-e2e", Port: 19443}
	if err := dxh.WriteSuiteConfig(dir, names); err != nil {
		t.Fatalf("WriteSuiteConfig: %v", err)
	}
	cfg, err := config.Load(filepath.Join(dir, "sag.yaml"))
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.Instance.Name != "sag-e2e" || cfg.Instance.Port != 19443 {
		t.Errorf("config.Load instance = %+v; want name=sag-e2e port=19443", cfg.Instance)
	}
}

func TestWriteSuiteConfigIsReadableByContainerUser(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sag.yaml")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dxh.WriteSuiteConfig(dir, instance.Names{Name: "sag-e2e", Port: 40123}); err != nil {
		t.Fatalf("WriteSuiteConfig: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("sag.yaml mode = %o; want 644", got)
	}
}
