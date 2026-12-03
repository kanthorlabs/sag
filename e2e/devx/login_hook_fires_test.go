//go:build devxe2e

package devx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	agentTests["CLAC10_LoginHookFires"] = func(t *testing.T, ctx context.Context) {
		CLAC10_LoginHookFires(t, ctx)
	}
}

func CLAC10_LoginHookFires(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	sagBin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("CLAC10: test binary: %v", err)
	}

	groupDir := t.TempDir()
	binDir := t.TempDir()
	markerDir := t.TempDir()
	markerFile := filepath.Join(markerDir, "hook-fired")

	stubSag := "#!/bin/sh\n"
	stubSag += "if [ \"$1\" = \"dependency\" ] && [ \"$2\" = \"refresh\" ]; then\n"
	stubSag += "  touch " + markerFile + "\n"
	stubSag += "fi\n"
	if err := os.WriteFile(filepath.Join(binDir, "sag"), []byte(stubSag), 0o755); err != nil {
		t.Fatalf("CLAC10: write stub sag: %v", err)
	}

	env, err := dxh.ChildEnv(os.Environ(), groupDir)
	if err != nil {
		t.Fatalf("CLAC10: child env: %v", err)
	}
	claudeDir := findEnvVal(env, "CLAUDE_CONFIG_DIR")
	if claudeDir == "" {
		t.Fatal("CLAC10: CLAUDE_CONFIG_DIR not set in child env")
	}
	env = append(env, "PATH="+dxh.TestPATH(binDir))
	home := os.Getenv("HOME")
	if home != "" {
		env = append(env, "HOME="+home)
	}
	sagCfgDir := dxh.CfgDir(home)
	env = append(env, "NODE_EXTRA_CA_CERTS="+filepath.Join(sagCfgDir, "ca.pem"))

	cmd := exec.CommandContext(ctx, sagBin, "agent", "setup", "claude-code", "--allow-tools", "no",
		"--login-hook", "yes",
		"--deny-rules", "no",
	)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("CLAC10: agent setup: %v\n%s", err, out)
	}

	claudeCmd := exec.CommandContext(ctx, "claude", "-p", "echo hi")
	claudeCmd.Env = env
	claudeCmd.Dir = t.TempDir()

	start := time.Now()
	claudeOut, _ := claudeCmd.CombinedOutput()
	t.Logf("CLAC10: claude output (%.1fs):\n%s", time.Since(start).Seconds(), claudeOut)

	if _, err := os.Stat(markerFile); err != nil {
		t.Fatalf("CLAC10: marker file not found after claude session start; hook did not fire")
	}
}
