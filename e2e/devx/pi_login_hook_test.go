//go:build devxe2e

package devx_test

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	agentTests["CLAC11_PiLoginHook"] = func(t *testing.T, ctx context.Context) {
		CLAC11_PiLoginHook(t, ctx)
	}
}

func CLAC11_PiLoginHook(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("CLAC11: test binary: %v", err)
	}

	binDir := t.TempDir()
	testHome := t.TempDir()
	piDir := t.TempDir()

	env := piLoginBaseEnv(t, testHome, piDir, binDir)

	t.Run("login_hook_yes_writes_file", func(t *testing.T) {
		code, out := runSetsid(ctx, bin, env, "agent", "setup", "pi",
			"--login-hook", "yes",
			"--deny-rules", "no",
		)
		if code != 0 {
			t.Fatalf("CLAC11: agent setup pi --login-hook yes: exit %d\n%s", code, out)
		}

		hookPath := filepath.Join(piDir, "extensions", dxh.SuiteNames().PiLoginHookFile())
		data, err := os.ReadFile(hookPath)
		if err != nil {
			t.Fatalf("CLAC11: %s not written: %v", dxh.SuiteNames().PiLoginHookFile(), err)
		}
		content := string(data)

		scanner := bufio.NewScanner(strings.NewReader(content))
		scanner.Scan()
		firstLine := scanner.Text()
		if !strings.Contains(firstLine, "sag") {
			t.Errorf("CLAC11: first line of sag-login.ts must contain 'sag'; got: %q", firstLine)
		}
		if !strings.Contains(content, "spawn") {
			t.Errorf("CLAC11: sag-login.ts must use spawn from child_process")
		}
		if !strings.Contains(content, "child_process") {
			t.Errorf("CLAC11: sag-login.ts must import from child_process")
		}
		if !strings.Contains(content, "session_start") {
			t.Errorf("CLAC11: sag-login.ts must handle session_start event")
		}
		if !strings.Contains(content, `spawn("sag", ["dependency", "refresh", "--expired", "--quiet"]`) {
			t.Errorf("CLAC11: sag-login.ts must run 'sag dependency refresh --expired --quiet'")
		}
	})

	t.Run("idempotent", func(t *testing.T) {
		hookPath := filepath.Join(piDir, "extensions", dxh.SuiteNames().PiLoginHookFile())
		before, err := os.ReadFile(hookPath)
		if err != nil {
			t.Fatalf("CLAC11: %s missing before idempotent run: %v", dxh.SuiteNames().PiLoginHookFile(), err)
		}

		code, out := runSetsid(ctx, bin, env, "agent", "setup", "pi",
			"--login-hook", "yes",
			"--deny-rules", "no",
		)
		if code != 0 {
			t.Fatalf("CLAC11: second run: exit %d\n%s", code, out)
		}

		after, err := os.ReadFile(hookPath)
		if err != nil {
			t.Fatalf("CLAC11: %s missing after idempotent run: %v", dxh.SuiteNames().PiLoginHookFile(), err)
		}
		if string(before) != string(after) {
			t.Errorf("CLAC11: %s changed on second run; want unchanged", dxh.SuiteNames().PiLoginHookFile())
		}
	})

	t.Run("login_hook_no_does_not_write", func(t *testing.T) {
		piDir2 := t.TempDir()
		env2 := piLoginBaseEnv(t, testHome, piDir2, binDir)

		code, out := runSetsid(ctx, bin, env2, "agent", "setup", "pi",
			"--login-hook", "no",
			"--deny-rules", "no",
		)
		if code != 0 {
			t.Fatalf("CLAC11: agent setup pi --login-hook no: exit %d\n%s", code, out)
		}

		hookPath := filepath.Join(piDir2, "extensions", "sag-login.ts")
		if _, err := os.Stat(hookPath); err == nil {
			t.Error("CLAC11: sag-login.ts must not be written with --login-hook no")
		}
	})
}

func piLoginBaseEnv(t *testing.T, home, piDir, binDir string) []string {
	t.Helper()
	var env []string
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		switch key {
		case "TMPDIR", "USER", "LANG", "SAG_CONFIG_DIR":
			env = append(env, e)
		case "XDG_RUNTIME_DIR":
			if runtime.GOOS == "linux" {
				env = append(env, e)
			}
		default:
			if strings.HasPrefix(key, "SAG_TEST_") {
				env = append(env, e)
			}
		}
	}
	env = append(env, "HOME="+home)
	env = append(env, "CLAUDE_CONFIG_DIR="+t.TempDir())
	env = append(env, "PI_CODING_AGENT_DIR="+piDir)
	env = append(env, "PATH="+dxh.TestPATH(binDir))
	return env
}
