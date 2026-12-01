package agentsetup

import (
	"context"
	"encoding/json"
	"errors"
	_ "github.com/kanthorlabs/sag/internal/adapter/postgres"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/prompt"
)

func TestAllowToolsAdds4RulesAndKeepsOtherKeys(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	settings := filepath.Join(dir, "settings.json")
	initial := `{"other":"value","permissions":{"deny":["Bash(sag credential delete:*)"]}}`
	if err := os.WriteFile(settings, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{Harness: HarnessClaudeCode, AllowTools: "yes"}
	if err := applyAllowTools(context.Background(), opts, dir); err != nil {
		t.Fatalf("applyAllowTools: %v", err)
	}

	data, err := os.ReadFile(settings)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("parse settings: %v", err)
	}
	if _, ok := top["other"]; !ok {
		t.Error("key 'other' was removed")
	}

	wantRules := instanceAllowTools(instance.Default())
	rules := mustReadAllowTools(t, settings)
	for _, rule := range wantRules {
		if !slices.Contains(rules, rule) {
			t.Errorf("rule %q missing after apply", rule)
		}
	}
	if len(rules) != len(wantRules) {
		t.Errorf("allow rules count = %d; want %d", len(rules), len(wantRules))
	}
}

func TestAllowToolsNoDuplicate(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	opts := Options{Harness: HarnessClaudeCode, AllowTools: "yes"}
	ctx := context.Background()

	if err := applyAllowTools(ctx, opts, dir); err != nil {
		t.Fatalf("first applyAllowTools: %v", err)
	}
	if err := applyAllowTools(ctx, opts, dir); err != nil {
		t.Fatalf("second applyAllowTools: %v", err)
	}

	wantRules := instanceAllowTools(instance.Default())
	rules := mustReadAllowTools(t, filepath.Join(dir, "settings.json"))
	if len(rules) != len(wantRules) {
		t.Errorf("allow rules count after second apply = %d; want %d (duplicate added)", len(rules), len(wantRules))
	}
}

func TestAllowToolsNoChangesNothing(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	settings := filepath.Join(dir, "settings.json")
	initial := `{"other":"value"}`
	if err := os.WriteFile(settings, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{Harness: HarnessClaudeCode, AllowTools: "no"}
	if err := applyAllowTools(context.Background(), opts, dir); err != nil {
		t.Fatalf("applyAllowTools: %v", err)
	}

	data, err := os.ReadFile(settings)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if string(data) != initial {
		t.Errorf("settings.json changed; got %s; want %s", data, initial)
	}
}

func TestAllowToolsPreservesUserRules(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	settings := filepath.Join(dir, "settings.json")
	initial := `{"permissions":{"allow":["MyCustomTool"]}}`
	if err := os.WriteFile(settings, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{Harness: HarnessClaudeCode, AllowTools: "yes"}
	if err := applyAllowTools(context.Background(), opts, dir); err != nil {
		t.Fatalf("applyAllowTools: %v", err)
	}

	wantRules := instanceAllowTools(instance.Default())
	rules := mustReadAllowTools(t, settings)
	if !slices.Contains(rules, "MyCustomTool") {
		t.Error("user rule 'MyCustomTool' was removed")
	}
	for _, rule := range wantRules {
		if !slices.Contains(rules, rule) {
			t.Errorf("sag rule %q missing after apply", rule)
		}
	}
}

func TestAllowToolsStoredAnswerReused(t *testing.T) {
	dir := t.TempDir()
	answersPath := filepath.Join(dir, "answers.json")
	claudeDir := filepath.Join(dir, "claude")

	opts := Options{
		Harness:     HarnessClaudeCode,
		DenyRules:   "no",
		AllowTools:  "yes",
		Home:        dir,
		Env:         map[string]string{"CLAUDE_CONFIG_DIR": claudeDir},
		AnswersPath: answersPath,
	}
	first, err := resolveAnswers(opts, noTerminalAsker())
	if err != nil {
		t.Fatalf("first resolveAnswers: %v", err)
	}
	if first.AllowTools != "yes" {
		t.Fatalf("first AllowTools = %q; want yes", first.AllowTools)
	}
	first.save()

	opts.AllowTools = ""
	second, err := resolveAnswers(opts, noTerminalAsker())
	if err != nil {
		t.Fatalf("second resolveAnswers: %v", err)
	}
	if second.AllowTools != "yes" {
		t.Errorf("second AllowTools = %q; want stored yes", second.AllowTools)
	}
}

func TestAllowToolsNoTerminalNoFlagExits3(t *testing.T) {
	dir := t.TempDir()
	claudeDir := filepath.Join(dir, "claude")

	opts := Options{
		Harness:   HarnessClaudeCode,
		Home:      dir,
		Env:       map[string]string{"CLAUDE_CONFIG_DIR": claudeDir},
		DenyRules: "no",
	}
	_, err := resolveAnswers(opts, noTerminalAsker())
	if err == nil {
		t.Fatal("resolveAnswers: want error for no terminal and no --allow-tools flag; got nil")
	}
	var refusal *prompt.RefusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("error type = %T; want *prompt.RefusalError", err)
	}
	if refusal.Flag != "--allow-tools" {
		t.Errorf("RefusalError.Flag = %q; want --allow-tools", refusal.Flag)
	}
}

func TestAllowToolsSymlinkKept(t *testing.T) {
	dir := t.TempDir()

	target := filepath.Join(dir, "real-settings.json")
	if err := os.WriteFile(target, []byte(`{}`), 0o640); err != nil {
		t.Fatal(err)
	}
	claudeDir := filepath.Join(dir, "claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(claudeDir, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	opts := Options{
		Harness:    HarnessClaudeCode,
		AllowTools: "yes",
		Home:       dir,
		Env:        map[string]string{"CLAUDE_CONFIG_DIR": claudeDir},
	}
	if err := applyAllowTools(context.Background(), opts, claudeDir); err != nil {
		t.Fatalf("applyAllowTools: %v", err)
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("Lstat symlink: %v", err)
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		t.Error("settings.json is no longer a symlink after applyAllowTools")
	}

	wantRules := instanceAllowTools(instance.Default())
	rules := mustReadAllowTools(t, link)
	for _, rule := range wantRules {
		if !slices.Contains(rules, rule) {
			t.Errorf("rule %q missing via symlink", rule)
		}
	}
}

func TestAllowToolsNonDefaultInstance(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	inst := instance.Names{Name: "sag-e2e", Port: 9443, Image: instance.DefaultImage}
	opts := Options{
		Harness:    HarnessClaudeCode,
		Names:      inst,
		AllowTools: "yes",
	}
	if err := applyAllowTools(context.Background(), opts, dir); err != nil {
		t.Fatalf("applyAllowTools: %v", err)
	}

	wantRules := instanceAllowTools(inst)
	rules := mustReadAllowTools(t, filepath.Join(dir, "settings.json"))
	for _, rule := range wantRules {
		if !slices.Contains(rules, rule) {
			t.Errorf("rule %q missing for non-default instance", rule)
		}
	}

	defaultRules := instanceAllowTools(instance.Default())
	for _, rule := range defaultRules {
		if slices.Contains(rules, rule) {
			t.Errorf("default rule %q present for non-default instance", rule)
		}
	}
}

func mustReadAllowTools(t *testing.T, path string) []string {
	t.Helper()
	rules, err := readAllowTools(path)
	if err != nil {
		t.Fatalf("readAllowTools: %v", err)
	}
	return rules
}

func TestAllowToolsRulesMatchPRD(t *testing.T) {
	dir := t.TempDir()
	restore := testWriteJSON(t)
	defer restore()

	opts := Options{Harness: HarnessClaudeCode, AllowTools: "yes"}
	if err := applyAllowTools(context.Background(), opts, dir); err != nil {
		t.Fatalf("applyAllowTools: %v", err)
	}

	want := []string{
		"mcp__sag__list_resources",
		"mcp__sag__sql_list_tables",
		"mcp__sag__sql_describe_table",
		"mcp__sag__sql_query",
	}
	got := mustReadAllowTools(t, filepath.Join(dir, "settings.json"))
	if !slices.Equal(got, want) {
		t.Fatalf("permissions.allow = %q; want %q", got, want)
	}
}
