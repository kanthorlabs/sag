package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordsArgsEnvDir(t *testing.T) {
	dir := t.TempDir()
	wd := t.TempDir()

	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(wd); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(prev) }()

	t.Setenv("HOME", t.TempDir())

	recordCall(dir, []string{"mcp", "list"})

	data, err := os.ReadFile(filepath.Join(dir, "stub_records.json"))
	if err != nil {
		t.Fatalf("read stub_records.json: %v", err)
	}
	var rec callRecord
	if err := json.Unmarshal(bytes.TrimSpace(data), &rec); err != nil {
		t.Fatalf("parse record: %v", err)
	}
	if len(rec.Argv) != 2 || rec.Argv[0] != "mcp" || rec.Argv[1] != "list" {
		t.Errorf("argv = %v; want [mcp list]", rec.Argv)
	}
	if _, ok := rec.Env["HOME"]; !ok {
		t.Error("env missing HOME")
	}
	wdReal, _ := filepath.EvalSymlinks(wd)
	if rec.Dir != wd && rec.Dir != wdReal {
		t.Errorf("dir = %q; want %q (or %q)", rec.Dir, wd, wdReal)
	}
}

func statusLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "Status: ") {
			return trimmed
		}
	}
	return ""
}

func TestClaudeStatusMatchesRecord(t *testing.T) {
	dir := t.TempDir()
	var stdout bytes.Buffer
	code := runClaude(&stdout, &bytes.Buffer{}, dir, []string{"mcp", "get", "sag"})
	if code != 0 {
		t.Fatalf("exit %d; want 0", code)
	}
	if !strings.HasPrefix(stdout.String(), "sag:\n") {
		t.Errorf("output %q; want the server name line first", stdout.String())
	}
	got := statusLine(stdout.String())
	if got != claudeSagStatus {
		t.Errorf("status = %q; want %q", got, claudeSagStatus)
	}

	harnessForms, err := os.ReadFile("../../../../e2e/devx/testdata/harness-forms.txt")
	if err != nil {
		t.Fatalf("read harness-forms.txt: %v", err)
	}
	recorded := statusLine(string(harnessForms))
	if recorded == "" {
		t.Fatal("harness-forms.txt has no Status: line")
	}
	if got != recorded {
		t.Errorf("fakeharness claude status %q != harness-forms.txt status %q", got, recorded)
	}
}

func TestClaudeStatusOverride(t *testing.T) {
	dir := t.TempDir()
	const failed = "Status: ✗ Failed to connect"
	if err := os.WriteFile(filepath.Join(dir, "claude_sag_status"), []byte(failed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if code := runClaude(&stdout, &bytes.Buffer{}, dir, []string{"mcp", "get", "sag"}); code != 0 {
		t.Fatalf("exit %d; want 0", code)
	}
	if got := statusLine(stdout.String()); got != failed {
		t.Errorf("status = %q; want %q", got, failed)
	}
}

func TestPiConnectedState(t *testing.T) {
	dir := t.TempDir()
	var stdout bytes.Buffer
	code := runPi(&stdout, &bytes.Buffer{}, dir, []string{"mcp", "list", "--json"})
	if code != 0 {
		t.Fatalf("exit %d; want 0", code)
	}
	var result struct {
		Servers []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		t.Fatalf("parse json: %v", err)
	}
	if len(result.Servers) != 1 || result.Servers[0].Name != "sag" || result.Servers[0].State != "connected" {
		t.Errorf("unexpected result: %+v", result)
	}
}

func TestClaudePortOverride(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "suite_port"), []byte("9443\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if code := runClaude(&stdout, &bytes.Buffer{}, dir, []string{"mcp", "get", "sag-e2e"}); code != 0 {
		t.Fatalf("exit %d; want 0", code)
	}
	if !strings.Contains(stdout.String(), "localhost:9443/mcp") {
		t.Errorf("output %q; want URL with port 9443", stdout.String())
	}
}

func TestPiMCPKeyOverride(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "suite_mcp_key"), []byte("sag-e2e\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if code := runPi(&stdout, &bytes.Buffer{}, dir, []string{"mcp", "list", "--json"}); code != 0 {
		t.Fatalf("exit %d; want 0", code)
	}
	var result struct {
		Servers []struct {
			Name string `json:"name"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		t.Fatalf("parse json: %v", err)
	}
	if len(result.Servers) != 1 || result.Servers[0].Name != "sag-e2e" {
		t.Errorf("server name = %v; want sag-e2e", result.Servers)
	}
}

func TestPiDisconnectedState(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pi_sag_state"), []byte("disconnected"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	code := runPi(&stdout, &bytes.Buffer{}, dir, []string{"mcp", "list", "--json"})
	if code == 0 {
		t.Fatal("exit 0; want non-zero for disconnected state")
	}
	var result struct {
		Servers []struct {
			State string `json:"state"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		t.Fatalf("parse json: %v", err)
	}
	if len(result.Servers) != 1 || result.Servers[0].State != "disconnected" {
		t.Errorf("state = %q; want disconnected", result.Servers[0].State)
	}
}
