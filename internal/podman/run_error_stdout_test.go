package podman

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRunKeepsStdoutOnFailure(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "podman")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'fail resource db: connect refused'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := Runner{Path: bin}.Run(context.Background(), nil, "exec", "sag", "sag", "resource", "test", "db")
	var re *RunError
	if !errors.As(err, &re) {
		t.Fatalf("Run error = %v; want *RunError", err)
	}
	if re.Stdout != "fail resource db: connect refused" {
		t.Fatalf("RunError.Stdout = %q; want the command stdout", re.Stdout)
	}
}
