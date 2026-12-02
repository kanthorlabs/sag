package agentsetup

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestPreToolUseHookAddedWithYes(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	paths := ClaudeCodePaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("install: %v", err)
	}

	data, err := os.ReadFile(paths.SettingsFile)
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}

	var top struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"SessionStart"`
			PreToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
					Timeout int    `json:"timeout"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(top.Hooks.SessionStart) == 0 {
		t.Fatal("SessionStart entry missing")
	}
	wantSSCmd := loginHookCommand + loginHookSessionStartSuffix
	ssFound := false
	for _, m := range top.Hooks.SessionStart {
		for _, h := range m.Hooks {
			if h.Command == wantSSCmd {
				ssFound = true
			}
		}
	}
	if !ssFound {
		t.Errorf("SessionStart hook command %q not found", wantSSCmd)
	}

	ptuFound := false
	for _, m := range top.Hooks.PreToolUse {
		if m.Matcher != instance.Default().AllowPattern() {
			continue
		}
		for _, h := range m.Hooks {
			if h.Command == loginHookCommand {
				ptuFound = true
				if h.Timeout != loginHookPreToolUseTimeout {
					t.Errorf("PreToolUse hook timeout = %d; want %d", h.Timeout, loginHookPreToolUseTimeout)
				}
			}
		}
	}
	if !ptuFound {
		t.Errorf("PreToolUse entry with matcher %q and command %q not found", instance.Default().AllowPattern(), loginHookCommand)
	}
}

func TestPreToolUseHookSecondRunIdempotent(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	paths := ClaudeCodePaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("first install: %v", err)
	}
	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("second install: %v", err)
	}

	data, _ := os.ReadFile(paths.SettingsFile)
	var top struct {
		Hooks struct {
			PreToolUse []json.RawMessage `json:"PreToolUse"`
		} `json:"hooks"`
	}
	_ = json.Unmarshal(data, &top)
	if len(top.Hooks.PreToolUse) != 1 {
		t.Errorf("second install: PreToolUse len = %d; want 1 (idempotent)", len(top.Hooks.PreToolUse))
	}
}

func TestPreToolUseHookNoAddsNeither(t *testing.T) {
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

func TestPreToolUseHookAddedWhenOnlySessionStartPresent(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	paths := ClaudeCodePaths(dir, dir, instance.Default())

	existing := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"sag credential refresh --expired --quiet","timeout":300}]}]}}`
	if err := os.WriteFile(paths.SettingsFile, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}
	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("install: %v", err)
	}

	data, _ := os.ReadFile(paths.SettingsFile)
	var top struct {
		Hooks struct {
			SessionStart []json.RawMessage `json:"SessionStart"`
			PreToolUse   []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(top.Hooks.SessionStart) != 1 {
		t.Errorf("SessionStart len = %d; want 1 (kept once)", len(top.Hooks.SessionStart))
	}

	ptuFound := false
	for _, m := range top.Hooks.PreToolUse {
		if m.Matcher != instance.Default().AllowPattern() {
			continue
		}
		for _, h := range m.Hooks {
			if h.Command == loginHookCommand {
				ptuFound = true
			}
		}
	}
	if !ptuFound {
		t.Errorf("PreToolUse entry not added when only SessionStart was present")
	}
}

func TestPreToolUseHookBothPresentPrintsOK(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	var buf bytes.Buffer
	SetOut(&buf)
	defer SetOut(os.Stdout)

	paths := ClaudeCodePaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("first install: %v", err)
	}
	buf.Reset()

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("second install: %v", err)
	}

	if !strings.Contains(buf.String(), "ok login-hook claude-code") {
		t.Errorf("output on second install = %q; want 'ok login-hook claude-code'", buf.String())
	}
}
