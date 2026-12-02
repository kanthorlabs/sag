package agentsetup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestInstallLoginHookClaudeCode(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	paths := ClaudeCodePaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("first install: %v", err)
	}

	data, err := os.ReadFile(paths.SettingsFile)
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	var top struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
					Timeout int    `json:"timeout"`
				} `json:"hooks"`
			} `json:"SessionStart"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(top.Hooks.SessionStart) == 0 {
		t.Fatal("hooks.SessionStart is empty")
	}
	h := top.Hooks.SessionStart[0].Hooks
	if len(h) == 0 {
		t.Fatal("hooks.SessionStart[0].hooks is empty")
	}
	wantSSCmd := loginHookCommand + loginHookSessionStartSuffix
	if h[0].Type != "command" {
		t.Errorf("type = %q; want command", h[0].Type)
	}
	if h[0].Command != wantSSCmd {
		t.Errorf("command = %q; want %q", h[0].Command, wantSSCmd)
	}
	if h[0].Timeout != loginHookSessionStartTimeout {
		t.Errorf("timeout = %d; want %d", h[0].Timeout, loginHookSessionStartTimeout)
	}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("second install: %v", err)
	}
	data2, _ := os.ReadFile(paths.SettingsFile)
	var top2 struct {
		Hooks struct {
			SessionStart []json.RawMessage `json:"SessionStart"`
		} `json:"hooks"`
	}
	_ = json.Unmarshal(data2, &top2)
	if len(top2.Hooks.SessionStart) != 1 {
		t.Errorf("second install: SessionStart len = %d; want 1 (idempotent)", len(top2.Hooks.SessionStart))
	}
}

func TestInstallLoginHookClaudeCodeNo(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	paths := ClaudeCodePaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessClaudeCode, LoginHook: "no", CfgDir: dir}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("install with no: %v", err)
	}

	if _, err := os.Stat(paths.SettingsFile); err == nil {
		data, _ := os.ReadFile(paths.SettingsFile)
		if strings.Contains(string(data), loginHookCommand) {
			t.Fatal("hook command found in settings.json after --login-hook no")
		}
	}
}

func TestInstallLoginHookPi(t *testing.T) {
	dir := t.TempDir()
	paths := PiPaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessPi, LoginHook: "yes", CfgDir: dir}

	if err := installLoginHookPi(opts, paths); err != nil {
		t.Fatalf("first install: %v", err)
	}

	loginFile := filepath.Join(paths.Dir, "extensions", "sag-login.ts")
	data, err := os.ReadFile(loginFile)
	if err != nil {
		t.Fatalf("read sag-login.ts: %v", err)
	}
	content := string(data)

	lines := strings.SplitN(content, "\n", 2)
	if lines[0] != loginHookMarker {
		t.Errorf("line 1 = %q; want %q", lines[0], loginHookMarker)
	}
	if !strings.Contains(content, "spawn") {
		t.Error("sag-login.ts must use spawn")
	}
	if strings.Contains(content, "spawnSync") {
		t.Error("sag-login.ts must not use spawnSync")
	}
	if !strings.Contains(content, "session_start") {
		t.Error("sag-login.ts must handle session_start")
	}

	stat1, _ := os.Stat(loginFile)
	if err := installLoginHookPi(opts, paths); err != nil {
		t.Fatalf("second install: %v", err)
	}
	stat2, _ := os.Stat(loginFile)
	if stat1.ModTime() != stat2.ModTime() {
		t.Log("second install rewrote the file (acceptable if content unchanged)")
	}
}

func TestInstallLoginHookPiNo(t *testing.T) {
	dir := t.TempDir()
	paths := PiPaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessPi, LoginHook: "no", CfgDir: dir}

	if err := installLoginHookPi(opts, paths); err != nil {
		t.Fatalf("install with no: %v", err)
	}

	loginFile := filepath.Join(paths.Dir, "extensions", "sag-login.ts")
	if _, err := os.Stat(loginFile); err == nil {
		t.Fatal("sag-login.ts should not exist after --login-hook no")
	}
}

func TestInstallLoginHookWithoutAnswerPrintsNothing(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()
	var buf bytes.Buffer
	SetOut(&buf)
	defer SetOut(os.Stdout)

	if err := installLoginHookClaudeCode(Options{Harness: HarnessClaudeCode, CfgDir: dir}, ClaudeCodePaths(dir, dir, instance.Default())); err != nil {
		t.Fatalf("claude-code install without answer: %v", err)
	}
	if err := installLoginHookPi(Options{Harness: HarnessPi, CfgDir: dir}, PiPaths(dir, dir, instance.Default())); err != nil {
		t.Fatalf("pi install without answer: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("output without a login-hook answer = %q; want empty", buf.String())
	}

	buf.Reset()
	if err := installLoginHookPi(Options{Harness: HarnessPi, LoginHook: "no", CfgDir: dir}, PiPaths(dir, dir, instance.Default())); err != nil {
		t.Fatalf("pi install with no: %v", err)
	}
	if !strings.Contains(buf.String(), "skip login-hook pi") {
		t.Fatalf("output with --login-hook no = %q; want skip line", buf.String())
	}
}
