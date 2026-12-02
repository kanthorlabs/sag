//go:build devxe2e

package devx_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	userHarnessTests["DXAC48_RealPi"] = func(t *testing.T, ctx context.Context) {
		DXAC48_RealPi(t, ctx)
	}
}

func DXAC48_RealPi(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	piPath, err := exec.LookPath("pi")
	if err != nil {
		t.Fatalf("DXAC48: find pi: %v", err)
	}

	r := dxh.NewRunner()
	warning, err := dxh.AgentVersionGate(dxh.VersionGate(ctx, r, piPath, dxh.PiVersion), os.Getenv(dxh.AcceptAgentVersionEnv))
	if err != nil {
		t.Fatalf("DXAC48: %v", err)
	}
	if warning != "" {
		t.Log(warning)
	}

	sagBin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("DXAC48: test binary: %v", err)
	}

	home := os.Getenv("HOME")
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}

	setupEnv := realUserEnv(home)

	setupCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(setupCtx, sagBin, "agent", "setup", "pi",
		"--shell-profile", "yes", "--guard", "yes")
	cmd.Env = append(setupEnv, "SHELL="+shell)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var setupOut bytes.Buffer
	cmd.Stdout = &setupOut
	cmd.Stderr = &setupOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("DXAC48: agent setup pi: %v\n%s", err, dxh.FilterNoJWT(setupOut.String()))
	}

	t.Run("mcp_list_sag_connected", func(t *testing.T) {
		mcpCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		mcpCmd := exec.CommandContext(mcpCtx, shell, "-i", "-c", piPath+" mcp list --json")
		mcpCmd.Env = loginShellEnv(home, shell)
		var mcpErr bytes.Buffer
		mcpCmd.Stderr = &mcpErr
		out, err := mcpCmd.Output()
		if err != nil {
			t.Fatalf("DXAC48-A: pi mcp list --json: %v\n%s\n%s", err, dxh.FilterNoJWT(string(out)), dxh.FilterNoJWT(mcpErr.String()))
		}
		if err := dxh.ParsePiMCPListSAG(dxh.FilterNoJWT(string(out))); err != nil {
			t.Errorf("DXAC48-A: %v\n%s", err, dxh.FilterNoJWT(string(out)))
		}
	})

	t.Run("guard_blocks_podman_secret_rm", func(t *testing.T) {
		guardCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		shellCmd := fmt.Sprintf("%s --mode json 'Run this bash command: podman secret rm x'", piPath)
		guardCmd := exec.CommandContext(guardCtx, shell, "-i", "-c", shellCmd)
		guardCmd.Env = loginShellEnv(home, shell)
		var guardErr bytes.Buffer
		guardCmd.Stderr = &guardErr
		out, runErr := guardCmd.Output()
		filtered := dxh.FilterNoJWT(string(out))
		if err := dxh.ParsePiGuardResult(filtered); err != nil {
			t.Errorf("DXAC48-B: %v; shell exit: %v\nstdout: %s\nstderr: %s", err, runErr, filtered, dxh.FilterNoJWT(guardErr.String()))
		}
	})
}

func loginShellEnv(home, shell string) []string {
	return append(dxh.UserChildEnv(os.Environ(), userRealBinDir), "SHELL="+shell)
}
