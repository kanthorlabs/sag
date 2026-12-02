package agentsetup

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestMigratesOldSessionStartToDetach(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	paths := ClaudeCodePaths(dir, dir, instance.Default())
	oldCmd := loginHookCommand
	other := `{"hooks":[{"type":"command","command":"other-hook","timeout":60}]}`
	existing := `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"` + oldCmd + `","timeout":300}]},` + other + `]}}`
	if err := os.WriteFile(paths.SettingsFile, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}
	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("install: %v", err)
	}

	data, err := os.ReadFile(paths.SettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	var top struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct {
					Command string `json:"command"`
					Timeout int    `json:"timeout"`
					Type    string `json:"type"`
				} `json:"hooks"`
			} `json:"SessionStart"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	wantSSCmd := loginHookCommand + loginHookSessionStartSuffix
	newCmdFound := false
	oldCmdFound := false
	for _, matcher := range top.Hooks.SessionStart {
		for _, h := range matcher.Hooks {
			if h.Command == wantSSCmd {
				newCmdFound = true
				if h.Timeout != loginHookSessionStartTimeout {
					t.Errorf("migrated SessionStart timeout = %d; want %d", h.Timeout, loginHookSessionStartTimeout)
				}
			}
			if h.Command == oldCmd {
				oldCmdFound = true
			}
		}
	}
	if !newCmdFound {
		t.Errorf("new SessionStart command %q not found after migration", wantSSCmd)
	}
	if oldCmdFound {
		t.Errorf("old SessionStart command %q still present after migration", oldCmd)
	}

	if !strings.Contains(string(data), "other-hook") {
		t.Error("other hook removed during migration; must be preserved")
	}
	if len(top.Hooks.SessionStart) != 2 {
		t.Errorf("SessionStart len = %d; want 2 (sag + other)", len(top.Hooks.SessionStart))
	}
}

func TestMigratesOldPreToolUseTimeout(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	inst := instance.Default()
	paths := ClaudeCodePaths(dir, dir, inst)
	matcher := inst.AllowPattern()
	oldJSON := `{"hooks":{"PreToolUse":[{"matcher":"` + matcher + `","hooks":[{"type":"command","command":"` + loginHookCommand + `","timeout":300}]}]}}`
	if err := os.WriteFile(paths.SettingsFile, []byte(oldJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}
	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("install: %v", err)
	}

	data, err := os.ReadFile(paths.SettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	var top struct {
		Hooks struct {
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

	for _, m := range top.Hooks.PreToolUse {
		if m.Matcher != matcher {
			continue
		}
		for _, h := range m.Hooks {
			if h.Command == loginHookCommand {
				if h.Timeout != loginHookPreToolUseTimeout {
					t.Errorf("PreToolUse timeout after migration = %d; want %d", h.Timeout, loginHookPreToolUseTimeout)
				}
			}
		}
	}
}

func TestIdempotentSecondRunAfterMigration(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	paths := ClaudeCodePaths(dir, dir, instance.Default())
	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: dir}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("first install: %v", err)
	}
	data1, _ := os.ReadFile(paths.SettingsFile)

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("second install: %v", err)
	}
	data2, _ := os.ReadFile(paths.SettingsFile)

	if string(data1) != string(data2) {
		t.Error("second install changed the file (not idempotent)")
	}
}

func TestNewTimeoutsInSettingsJSON(t *testing.T) {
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
		t.Fatal(err)
	}
	var top struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct {
					Command string `json:"command"`
					Timeout int    `json:"timeout"`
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

	wantSSCmd := loginHookCommand + loginHookSessionStartSuffix
	for _, m := range top.Hooks.SessionStart {
		for _, h := range m.Hooks {
			if h.Command == wantSSCmd {
				if h.Timeout != loginHookSessionStartTimeout {
					t.Errorf("SessionStart timeout = %d; want %d", h.Timeout, loginHookSessionStartTimeout)
				}
			}
		}
	}

	for _, m := range top.Hooks.PreToolUse {
		for _, h := range m.Hooks {
			if h.Command == loginHookCommand {
				if h.Timeout != loginHookPreToolUseTimeout {
					t.Errorf("PreToolUse timeout = %d; want %d", h.Timeout, loginHookPreToolUseTimeout)
				}
			}
		}
	}
}
