package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
)

func fakePodmanWithReloadAnswer(t *testing.T, stderr string, code int) podman.Runner {
	t.Helper()
	path := filepath.Join(t.TempDir(), "podman")
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '" + stderr + "' >&2\nexit " + strconv.Itoa(code) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return podman.Runner{Path: path}
}

func TestDepReloadMapsLoginRequiredAnswer(t *testing.T) {
	reload := makeDepReloadFn(fakePodmanWithReloadAnswer(t, "sag: reload failed: login_required", 1), instance.Default())
	err := reload(context.Background(), "bastion", []byte("{}"))
	if !errors.Is(err, depstatus.ErrLoginRequired) {
		t.Fatalf("reload error = %v; want login_required", err)
	}
}

func TestDepReloadKeepsOtherFailures(t *testing.T) {
	reload := makeDepReloadFn(fakePodmanWithReloadAnswer(t, "sag: reload failed: context deadline exceeded", 1), instance.Default())
	err := reload(context.Background(), "bastion", []byte("{}"))
	if err == nil || errors.Is(err, depstatus.ErrLoginRequired) {
		t.Fatalf("reload error = %v; want a failure other than login_required", err)
	}
	if !strings.Contains(err.Error(), "context deadline exceeded") {
		t.Fatalf("reload error = %v; want the daemon answer in the error", err)
	}
}
