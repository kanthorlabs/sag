package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadInstanceNamesAbsent(t *testing.T) {
	dir := t.TempDir()
	n, err := loadInstanceNames(dir)
	if err != nil {
		t.Fatalf("absent: %v", err)
	}
	if !n.IsDefault() {
		t.Errorf("absent: want default, got %+v", n)
	}
}

func TestLoadInstanceNamesPresent(t *testing.T) {
	dir := t.TempDir()
	content := "version: 1\nserver:\n  tls_cert: secret:sag-e2e-tls-cert\n  tls_key: secret:sag-e2e-tls-key\ninstance:\n  name: sag-e2e\n  port: 8444\nresources: {}\n"
	if err := os.WriteFile(filepath.Join(dir, "sag.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := loadInstanceNames(dir)
	if err != nil {
		t.Fatalf("present: %v", err)
	}
	if n.Name != "sag-e2e" || n.Port != 8444 {
		t.Errorf("present: got %+v; want name=sag-e2e port=8444", n)
	}
}

func TestLoadInstanceNamesInvalid(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sag.yaml"), []byte(":::"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := loadInstanceNames(dir)
	if err == nil {
		t.Fatal("invalid yaml: want error, got nil")
	}
}
