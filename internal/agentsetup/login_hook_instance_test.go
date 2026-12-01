package agentsetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestLoginHookTargetsInstanceConfigDir(t *testing.T) {
	home := t.TempDir()
	cfgDir := filepath.Join(t.TempDir(), "it's-e2e")
	restore := testWriteJSON(t)
	defer restore()

	inst := instance.Default()
	inst.Name = "sag-e2e"
	paths := ClaudeCodePaths(home, home, inst)
	opts := Options{Harness: HarnessClaudeCode, LoginHook: "yes", CfgDir: cfgDir, Names: inst}

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("install: %v", err)
	}

	data, err := os.ReadFile(paths.SettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	var top struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatal(err)
	}
	want := `SAG_CONFIG_DIR='` + filepath.Dir(cfgDir) + `/it'\''s-e2e' sag credential refresh --expired --quiet`
	for _, event := range []string{"SessionStart", "PreToolUse"} {
		entries := top.Hooks[event]
		if len(entries) != 1 || len(entries[0].Hooks) != 1 {
			t.Fatalf("%s entries = %+v; want one hook", event, entries)
		}
		if got := entries[0].Hooks[0].Command; got != want {
			t.Errorf("%s command = %q; want %q", event, got, want)
		}
	}
	if top.Hooks["PreToolUse"][0].Matcher != inst.AllowPattern() {
		t.Errorf("PreToolUse matcher = %q; want %q", top.Hooks["PreToolUse"][0].Matcher, inst.AllowPattern())
	}

	if !loginHookPreToolUsePresent(paths.SettingsFile, inst.AllowPattern(), instanceLoginHookCommand(opts)) {
		t.Error("presence check does not find the installed instance hook")
	}
	if ok, _ := loginHookClaudeCodePresent(paths.SettingsFile, loginHookCommand); ok {
		t.Error("default instance hook reported present after only the sag-e2e hook was installed")
	}
}
