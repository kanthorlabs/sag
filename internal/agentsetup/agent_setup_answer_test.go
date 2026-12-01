package agentsetup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/internal/hoststate"
)

func TestSaveAgentSetupAnswerClaudeCodeWithEnv(t *testing.T) {
	dir := t.TempDir()
	claudeDir := filepath.Join(dir, "claude")
	answersPath := filepath.Join(dir, "answers.json")

	opts := Options{
		Harness:     HarnessClaudeCode,
		Home:        dir,
		Env:         map[string]string{"CLAUDE_CONFIG_DIR": claudeDir},
		AnswersPath: answersPath,
	}
	saveAgentSetupAnswer(opts)

	got := readAgentSetupAnswer(t, answersPath, AgentSetupKey(HarnessClaudeCode, claudeDir))
	if got != "yes" {
		t.Errorf("agent_setup key = %q; want yes", got)
	}
}

func TestSaveAgentSetupAnswerClaudeCodeDefaultHome(t *testing.T) {
	dir := t.TempDir()
	answersPath := filepath.Join(dir, "answers.json")

	opts := Options{
		Harness:     HarnessClaudeCode,
		Home:        dir,
		Env:         map[string]string{},
		AnswersPath: answersPath,
	}
	saveAgentSetupAnswer(opts)

	wantDir := filepath.Join(dir, ".claude")
	got := readAgentSetupAnswer(t, answersPath, AgentSetupKey(HarnessClaudeCode, wantDir))
	if got != "yes" {
		t.Errorf("agent_setup key = %q; want yes", got)
	}
}

func TestSaveAgentSetupAnswerPi(t *testing.T) {
	dir := t.TempDir()
	piDir := filepath.Join(dir, "piagent")
	answersPath := filepath.Join(dir, "answers.json")

	opts := Options{
		Harness:     HarnessPi,
		Home:        dir,
		Env:         map[string]string{"PI_CODING_AGENT_DIR": piDir},
		AnswersPath: answersPath,
	}
	saveAgentSetupAnswer(opts)

	got := readAgentSetupAnswer(t, answersPath, AgentSetupKey(HarnessPi, piDir))
	if got != "yes" {
		t.Errorf("agent_setup key = %q; want yes", got)
	}
}

func TestSaveAgentSetupAnswerNoAnswersPath(t *testing.T) {
	opts := Options{
		Harness:     HarnessClaudeCode,
		Home:        t.TempDir(),
		Env:         map[string]string{},
		AnswersPath: "",
	}
	saveAgentSetupAnswer(opts)
}

func TestSaveAgentSetupAnswerPreservesOtherKeys(t *testing.T) {
	dir := t.TempDir()
	answersPath := filepath.Join(dir, "answers.json")

	existing := hoststate.Answers{
		Autostart:  "no",
		PodmanPath: "/opt/podman/bin/podman",
		AgentSetup: map[string]string{"pi:/home/user/.pi/agent": "no"},
	}
	raw, _ := json.Marshal(existing)
	if err := os.WriteFile(answersPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	claudeDir := filepath.Join(dir, "claude")
	opts := Options{
		Harness:     HarnessClaudeCode,
		Home:        dir,
		Env:         map[string]string{"CLAUDE_CONFIG_DIR": claudeDir},
		AnswersPath: answersPath,
	}
	saveAgentSetupAnswer(opts)

	var got hoststate.Answers
	data, err := os.ReadFile(answersPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.Autostart != "no" {
		t.Errorf("autostart = %q; want no", got.Autostart)
	}
	if got.PodmanPath != "/opt/podman/bin/podman" {
		t.Errorf("podman_path = %q; want /opt/podman/bin/podman", got.PodmanPath)
	}
	if got.AgentSetup["pi:/home/user/.pi/agent"] != "no" {
		t.Errorf("pi key = %q; want no", got.AgentSetup["pi:/home/user/.pi/agent"])
	}
	wantKey := AgentSetupKey(HarnessClaudeCode, claudeDir)
	if got.AgentSetup[wantKey] != "yes" {
		t.Errorf("claude-code key = %q; want yes", got.AgentSetup[wantKey])
	}
}

func TestRunFailureDoesNotWriteAgentSetupAnswer(t *testing.T) {
	dir := t.TempDir()
	answersPath := filepath.Join(dir, "answers.json")

	claudeDir := filepath.Join(dir, "claude")
	key := AgentSetupKey(HarnessClaudeCode, claudeDir)
	existing := hoststate.Answers{
		AgentSetup: map[string]string{key: "no"},
	}
	raw, _ := json.Marshal(existing)
	if err := os.WriteFile(answersPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	opts := Options{
		Harness:     HarnessClaudeCode,
		Sub:         "claude-code",
		URL:         "https://localhost:8443/mcp",
		Home:        dir,
		GOOS:        "darwin",
		DenyRules:   "no",
		AllowTools:  "no",
		LoginHook:   "no",
		UnderLock:   true,
		AnswersPath: answersPath,
		Env:         map[string]string{"CLAUDE_CONFIG_DIR": claudeDir, "PATH": ""},
	}
	_ = run(context.Background(), opts)

	got := readAgentSetupAnswer(t, answersPath, key)
	if got != "no" {
		t.Errorf("agent_setup key = %q after failed run; want no", got)
	}
}

func TestSaveAgentSetupAnswerMode0600(t *testing.T) {
	dir := t.TempDir()
	answersPath := filepath.Join(dir, "answers.json")

	opts := Options{
		Harness:     HarnessClaudeCode,
		Home:        dir,
		Env:         map[string]string{},
		AnswersPath: answersPath,
	}
	saveAgentSetupAnswer(opts)

	info, err := os.Stat(answersPath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("answers.json mode = %04o; want 0600", info.Mode().Perm())
	}
}

func readAgentSetupAnswer(t *testing.T, answersPath, key string) string {
	t.Helper()
	data, err := os.ReadFile(answersPath)
	if err != nil {
		t.Fatalf("ReadFile %s: %v", answersPath, err)
	}
	var a hoststate.Answers
	if err := json.Unmarshal(data, &a); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	return a.AgentSetup[key]
}
