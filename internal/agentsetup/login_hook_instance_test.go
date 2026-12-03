package agentsetup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	baseCmd := `SAG_CONFIG_DIR='` + filepath.Dir(cfgDir) + `/it'\''s-e2e' sag dependency refresh --expired --quiet`
	wantSS := baseCmd + " --detach"
	wantPTU := baseCmd

	ssEntries := top.Hooks["SessionStart"]
	if len(ssEntries) != 1 || len(ssEntries[0].Hooks) != 1 {
		t.Fatalf("SessionStart entries = %+v; want one hook", ssEntries)
	}
	if got := ssEntries[0].Hooks[0].Command; got != wantSS {
		t.Errorf("SessionStart command = %q; want %q", got, wantSS)
	}

	ptuEntries := top.Hooks["PreToolUse"]
	if len(ptuEntries) != 1 || len(ptuEntries[0].Hooks) != 1 {
		t.Fatalf("PreToolUse entries = %+v; want one hook", ptuEntries)
	}
	if got := ptuEntries[0].Hooks[0].Command; got != wantPTU {
		t.Errorf("PreToolUse command = %q; want %q", got, wantPTU)
	}

	if top.Hooks["PreToolUse"][0].Matcher != inst.AllowPattern() {
		t.Errorf("PreToolUse matcher = %q; want %q", top.Hooks["PreToolUse"][0].Matcher, inst.AllowPattern())
	}

	if preToolUseStatus(paths.SettingsFile, inst.AllowPattern(), instanceLoginHookCommand(opts), loginHookPreToolUseTimeout) == hookEntryAbsent {
		t.Error("presence check does not find the installed instance hook")
	}
	if sessionStartStatus(paths.SettingsFile, loginHookCommand, loginHookCommand+loginHookSessionStartSuffix) != hookEntryAbsent {
		t.Error("default instance hook reported present after only the sag-e2e hook was installed")
	}
}

func TestPiLoginHookPerInstance(t *testing.T) {
	piDir := t.TempDir()
	cfgDir := filepath.Join(t.TempDir(), `cfg "e2e"`)
	inst := instance.Default()
	inst.Name = "sag-e2e"
	opts := Options{Harness: HarnessPi, LoginHook: "yes", CfgDir: cfgDir, Names: inst}

	if err := installLoginHookPi(opts, PiPaths(piDir, piDir, inst)); err != nil {
		t.Fatalf("install: %v", err)
	}

	if _, err := os.Stat(filepath.Join(piDir, "extensions", "sag-login.ts")); !os.IsNotExist(err) {
		t.Fatalf("sag-login.ts stat = %v; the default instance hook must not be written", err)
	}
	data, err := os.ReadFile(filepath.Join(piDir, "extensions", "sag-e2e-login.ts"))
	if err != nil {
		t.Fatalf("read sag-e2e-login.ts: %v", err)
	}
	quoted, _ := json.Marshal(cfgDir)
	want := "const configDir = " + string(quoted) + ";"
	if !strings.Contains(string(data), want) {
		t.Errorf("sag-e2e-login.ts lacks %q", want)
	}
	if !strings.HasPrefix(string(data), loginHookMarker+"\n") {
		t.Error("sag-e2e-login.ts lacks the managed marker on line 1")
	}
}

func TestPiLoginHookDefaultInstanceUnchanged(t *testing.T) {
	piDir := t.TempDir()
	opts := Options{Harness: HarnessPi, LoginHook: "yes", CfgDir: t.TempDir()}

	if err := installLoginHookPi(opts, PiPaths(piDir, piDir, instance.Default())); err != nil {
		t.Fatalf("install: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(piDir, "extensions", "sag-login.ts"))
	if err != nil {
		t.Fatalf("read sag-login.ts: %v", err)
	}
	if string(data) != string(sagLoginTS) {
		t.Error("default instance sag-login.ts differs from the embedded file")
	}
}
