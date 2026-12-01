package agentsetup

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/internal/prompt"
)

func noTerminalAsker() prompt.Asker {
	return prompt.Asker{Open: func() (io.ReadWriteCloser, error) {
		return nil, errors.New("no terminal")
	}}
}

func writeAWSSSMYAML(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "sag.yaml")
	content := `version: 1
dependencies:
  ssm1:
    kind: aws-ssm
    target: i-0000000000000000
    region: us-east-1
    profile: myprofile
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write sag.yaml: %v", err)
	}
	return path
}

func writeNoDepYAML(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "sag.yaml")
	content := "version: 1\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write sag.yaml: %v", err)
	}
	return path
}

func TestHasAWSSSMDepTrue(t *testing.T) {
	dir := t.TempDir()
	path := writeAWSSSMYAML(t, dir)
	if !hasAWSSSMDep(path) {
		t.Error("hasAWSSSMDep: want true for sag.yaml with aws-ssm dep; got false")
	}
}

func TestHasAWSSSMDepFalse(t *testing.T) {
	dir := t.TempDir()
	path := writeNoDepYAML(t, dir)
	if hasAWSSSMDep(path) {
		t.Error("hasAWSSSMDep: want false for sag.yaml without aws-ssm dep; got true")
	}
}

func TestHasAWSSSMDepReadsYAMLNotText(t *testing.T) {
	dir := t.TempDir()
	quoted := filepath.Join(dir, "quoted.yaml")
	if err := os.WriteFile(quoted, []byte("version: 1\ndependencies:\n  ssm1:\n    kind: \"aws-ssm\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasAWSSSMDep(quoted) {
		t.Error("hasAWSSSMDep: want true for a quoted aws-ssm kind; got false")
	}
	commented := filepath.Join(dir, "commented.yaml")
	if err := os.WriteFile(commented, []byte("version: 1\n# kind: aws-ssm\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hasAWSSSMDep(commented) {
		t.Error("hasAWSSSMDep: want false when aws-ssm appears only in a comment; got true")
	}
}

func TestHasAWSSSMDepMissingFile(t *testing.T) {
	if hasAWSSSMDep("/nonexistent/sag.yaml") {
		t.Error("hasAWSSSMDep: want false for missing file; got true")
	}
}

func TestResolveAnswersNoAWSSSMNoTerminalNoFlag(t *testing.T) {
	dir := t.TempDir()
	sagPath := writeNoDepYAML(t, dir)

	opts := Options{
		Harness:     HarnessClaudeCode,
		SAGYamlPath: sagPath,
		DenyRules:   "no",
		AllowTools:  "no",
		Asker:       noTerminalAsker(),
	}
	answers, err := resolveAnswers(opts, opts.Asker)
	if err != nil {
		t.Fatalf("resolveAnswers with no aws-ssm dep and no terminal: want nil; got %v", err)
	}
	if answers.LoginHook != "" {
		t.Errorf("LoginHook = %q; want empty (no question asked)", answers.LoginHook)
	}
}

func TestResolveAnswersNoAWSSSMNoTerminalFlagYes(t *testing.T) {
	dir := t.TempDir()
	sagPath := writeNoDepYAML(t, dir)

	opts := Options{
		Harness:     HarnessClaudeCode,
		SAGYamlPath: sagPath,
		DenyRules:   "no",
		AllowTools:  "no",
		LoginHook:   "yes",
		Asker:       noTerminalAsker(),
	}
	answers, err := resolveAnswers(opts, opts.Asker)
	if err != nil {
		t.Fatalf("resolveAnswers with no aws-ssm dep and --login-hook yes: %v", err)
	}
	if answers.LoginHook != "yes" {
		t.Errorf("LoginHook = %q; want yes", answers.LoginHook)
	}
}

func TestResolveAnswersAWSSSMNoTerminalNoFlag(t *testing.T) {
	dir := t.TempDir()
	sagPath := writeAWSSSMYAML(t, dir)

	opts := Options{
		Harness:     HarnessClaudeCode,
		SAGYamlPath: sagPath,
		DenyRules:   "no",
		AllowTools:  "no",
		Asker:       noTerminalAsker(),
	}
	_, err := resolveAnswers(opts, opts.Asker)
	if err == nil {
		t.Fatal("resolveAnswers with aws-ssm dep and no terminal: want error; got nil")
	}
	var refusal *prompt.RefusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("error type = %T; want *prompt.RefusalError", err)
	}
	if refusal.Flag != "--login-hook" {
		t.Errorf("RefusalError.Flag = %q; want --login-hook", refusal.Flag)
	}
}

func TestResolveAnswersPiNoAWSSSMNoTerminalNoFlag(t *testing.T) {
	dir := t.TempDir()
	sagPath := writeNoDepYAML(t, dir)

	opts := Options{
		Harness:      HarnessPi,
		SAGYamlPath:  sagPath,
		ShellProfile: "no",
		Guard:        "no",
		Asker:        noTerminalAsker(),
	}
	answers, err := resolveAnswers(opts, opts.Asker)
	if err != nil {
		t.Fatalf("resolveAnswers pi with no aws-ssm dep and no terminal: want nil; got %v", err)
	}
	if answers.LoginHook != "" {
		t.Errorf("LoginHook = %q; want empty (no question asked)", answers.LoginHook)
	}
}
