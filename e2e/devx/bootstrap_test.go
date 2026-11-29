//go:build devxe2e

package devx_test

import (
	"context"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func runBootstrapNoTerminal(t *testing.T, ctx context.Context, sagBin string, childEnv []string, extraArgs ...string) (stdout, stderr string, code int) {
	t.Helper()
	testCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	args := []string{"bootstrap", "--autostart", "no", "--agent-setup", "claude-code=no", "--agent-setup", "pi=no"}
	args = append(args, extraArgs...)

	cmd := exec.CommandContext(testCtx, sagBin, args...)
	cmd.Env = childEnv
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	runErr := cmd.Run()
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("runBootstrapNoTerminal: %v", runErr)
		}
	}
	return stdoutBuf.String(), stderrBuf.String(), code
}
