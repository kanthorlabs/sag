//go:build devxe2e

package devx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func testBootstrapNoTerminal(t *testing.T, ctx context.Context, groupDir, binDir string) {
	t.Helper()

	sagBin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("DXAC04: test binary: %v", err)
	}

	r := dxh.NewRunner()
	secretsBefore, err := r.Output(ctx, "podman", "secret", "ls", "--format", "{{.Name}}")
	if err != nil {
		t.Fatalf("DXAC04: list secrets before: %v", err)
	}

	env, err := dxh.ChildEnv(os.Environ(), groupDir)
	if err != nil {
		t.Fatalf("DXAC04: child env: %v", err)
	}
	freshCfgDir := filepath.Join(t.TempDir(), "cfg")
	env = append(env, "SAG_CONFIG_DIR="+freshCfgDir)
	env = append(env, "PATH="+dxh.TestPATH(binDir))

	testCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(testCtx, sagBin, "bootstrap")
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("DXAC04: run sag-devxtest bootstrap: %v", runErr)
		}
	}

	if code != 3 {
		t.Fatalf("DXAC04: exit code = %d; want 3; stdout=%s stderr=%s", code, stdoutBuf.String(), stderrBuf.String())
	}

	combined := stdoutBuf.String() + stderrBuf.String()
	if !strings.Contains(combined, "--autostart") {
		t.Fatalf("DXAC04: output does not name --autostart; stdout=%s stderr=%s", stdoutBuf.String(), stderrBuf.String())
	}

	if _, statErr := os.Stat(freshCfgDir); statErr == nil {
		t.Fatalf("DXAC04: SAG_CONFIG_DIR %s exists after exit 3; want absent", freshCfgDir)
	}

	secretsAfter, err := r.Output(ctx, "podman", "secret", "ls", "--format", "{{.Name}}")
	if err != nil {
		t.Fatalf("DXAC04: list secrets after: %v", err)
	}
	before := strings.Fields(strings.TrimSpace(string(secretsBefore)))
	after := strings.Fields(strings.TrimSpace(string(secretsAfter)))
	beforeSet := make(map[string]bool, len(before))
	for _, s := range before {
		beforeSet[s] = true
	}
	for _, s := range after {
		if !beforeSet[s] {
			t.Fatalf("DXAC04: secret %q created after exit 3; want none created", s)
		}
	}
}
