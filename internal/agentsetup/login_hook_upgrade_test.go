package agentsetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type installedHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

func writeOutdatedLoginHooks(t *testing.T, opts Options) HarnessPaths {
	t.Helper()
	paths := harnessPathsFromOpts(opts)
	if err := os.MkdirAll(filepath.Dir(paths.SettingsFile), 0o700); err != nil {
		t.Fatal(err)
	}
	old := map[string]any{
		"hooks": map[string]any{
			"SessionStart": []any{map[string]any{"hooks": []any{
				map[string]any{"type": "command", "command": instanceLoginHookCommand(opts), "timeout": 300},
			}}},
			"PreToolUse": []any{map[string]any{"matcher": opts.inst().AllowPattern(), "hooks": []any{
				map[string]any{"type": "command", "command": instanceLoginHookCommand(opts), "timeout": 300},
			}}},
		},
	}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.SettingsFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return paths
}

func readInstalledHooks(t *testing.T, settingsFile string) (sessionStart, preToolUse []installedHook) {
	t.Helper()
	data, err := os.ReadFile(settingsFile)
	if err != nil {
		t.Fatal(err)
	}
	var top struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []installedHook `json:"hooks"`
			} `json:"SessionStart"`
			PreToolUse []struct {
				Hooks []installedHook `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatal(err)
	}
	for _, m := range top.Hooks.SessionStart {
		sessionStart = append(sessionStart, m.Hooks...)
	}
	for _, m := range top.Hooks.PreToolUse {
		preToolUse = append(preToolUse, m.Hooks...)
	}
	return sessionStart, preToolUse
}

func TestUpgradesOutdatedHooksWithoutLoginHookAnswer(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()
	opts := Options{Harness: HarnessClaudeCode, Home: dir, CfgDir: dir, Env: map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude")}}
	paths := writeOutdatedLoginHooks(t, opts)

	if err := installLoginHookClaudeCode(opts, paths); err != nil {
		t.Fatalf("install: %v", err)
	}

	ss, ptu := readInstalledHooks(t, paths.SettingsFile)
	wantSS := installedHook{Type: "command", Command: instanceLoginHookSessionStartCommand(opts), Timeout: loginHookSessionStartTimeout}
	if len(ss) != 1 || ss[0] != wantSS {
		t.Errorf("SessionStart hooks = %+v; want [%+v]", ss, wantSS)
	}
	wantPTU := installedHook{Type: "command", Command: instanceLoginHookCommand(opts), Timeout: loginHookPreToolUseTimeout}
	if len(ptu) != 1 || ptu[0] != wantPTU {
		t.Errorf("PreToolUse hooks = %+v; want [%+v]", ptu, wantPTU)
	}
}

func TestOutdatedHooksAskNoLoginHookQuestion(t *testing.T) {
	dir := t.TempDir()
	sagYaml := filepath.Join(dir, "sag.yaml")
	if err := os.WriteFile(sagYaml, []byte("dependencies:\n  bastion:\n    kind: aws-ssm\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		Harness:     HarnessClaudeCode,
		DenyRules:   "no",
		AllowTools:  "no",
		Home:        dir,
		CfgDir:      dir,
		SAGYamlPath: sagYaml,
		Env:         map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude")},
	}
	writeOutdatedLoginHooks(t, opts)

	if _, err := resolveAnswers(opts, noTerminalAsker()); err != nil {
		t.Fatalf("resolveAnswers with outdated login hooks: %v; want no login hook question", err)
	}
}
