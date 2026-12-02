package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/agentsetup"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/stepline"
	"github.com/kanthorlabs/sag/internal/tailscale"
)

func TestNextCommandAgents(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	d := agentTestDeps(dir)
	d.Print = &out

	as := &agentRunState{
		detected: []harnessDet{
			{harness: agentsetup.HarnessClaudeCode, sub: "claude-code"},
			{harness: agentsetup.HarnessPi, sub: "pi"},
		},
		completed: []harnessDet{
			{harness: agentsetup.HarnessClaudeCode, sub: "claude-code"},
			{harness: agentsetup.HarnessPi, sub: "pi"},
		},
	}
	s := &State{Instance: instance.Default(), Out: stepline.New(io.Discard)}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "--agent claude-code") {
		t.Fatalf("output missing --agent claude-code; got:\n%s", output)
	}
	if !strings.Contains(output, "--agent pi") {
		t.Fatalf("output missing --agent pi; got:\n%s", output)
	}
	if !strings.Contains(output, "https://localhost:8443/mcp") {
		t.Fatalf("output missing endpoint; got:\n%s", output)
	}
}

func TestNextCommandOneAgent(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	d := agentTestDeps(dir)
	d.Print = &out

	as := &agentRunState{
		detected: []harnessDet{
			{harness: agentsetup.HarnessClaudeCode, sub: "claude-code"},
			{harness: agentsetup.HarnessPi, sub: "pi"},
		},
		completed: []harnessDet{
			{harness: agentsetup.HarnessClaudeCode, sub: "claude-code"},
		},
	}
	s := &State{Instance: instance.Default(), Out: stepline.New(io.Discard)}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "--agent claude-code") {
		t.Fatalf("output missing --agent claude-code; got:\n%s", output)
	}
	if strings.Contains(output, "--agent pi") {
		t.Fatalf("output has --agent pi but pi was not completed; got:\n%s", output)
	}
	if !strings.Contains(output, "sag agent setup pi") {
		t.Fatalf("output missing 'sag agent setup pi'; got:\n%s", output)
	}
}

func TestNoCompletedHarness(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	d := agentTestDeps(dir)
	d.Print = &out

	as := &agentRunState{
		detected:  []harnessDet{{harness: agentsetup.HarnessClaudeCode, sub: "claude-code"}},
		completed: nil,
	}
	s := &State{Instance: instance.Default(), Out: stepline.New(io.Discard)}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "--agent <sub>") {
		t.Fatalf("output missing --agent <sub> placeholder; got:\n%s", output)
	}
	if strings.Contains(output, "--agent claude-code") {
		t.Fatalf("output has --agent claude-code but no completed harness; got:\n%s", output)
	}
	if !strings.Contains(output, "sag agent setup claude-code") {
		t.Fatalf("output missing 'sag agent setup claude-code'; got:\n%s", output)
	}
}

func TestNextCommandNoDetectedHarness(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	d := agentTestDeps(dir)
	d.Print = &out

	as := &agentRunState{}
	s := &State{Instance: instance.Default(), Out: stepline.New(io.Discard)}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "--agent <sub>") {
		t.Fatalf("output missing --agent <sub> placeholder; got:\n%s", output)
	}
}

func TestNextCommandTailscaleSteps(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	d := agentTestDeps(dir)
	d.Print = &out

	as := &agentRunState{
		completed: []harnessDet{{harness: agentsetup.HarnessClaudeCode, sub: "claude-code"}},
	}
	s := &State{
		Instance:       instance.Default(),
		Out:            stepline.New(io.Discard),
		TailscaleState: tailscale.State{Address: "100.64.0.1"},
	}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "100.64.0.1") {
		t.Fatalf("output missing tailscale address; got:\n%s", output)
	}
}

func TestTailscaleStepsNotPrintedWhenDown(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer

	d := agentTestDeps(dir)
	d.Print = &out

	as := &agentRunState{}
	s := &State{
		Instance: instance.Default(),
		Out:      stepline.New(io.Discard),
		TailscaleState: tailscale.State{
			Address:    "100.64.0.1",
			SkipReason: tailscale.SkipDown,
		},
	}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if strings.Contains(output, "100.64.0.1") {
		t.Fatalf("tailscale steps printed when Tailscale is down; got:\n%s", output)
	}
}

func TestCATrustConflictStep15Runs(t *testing.T) {
	dir := t.TempDir()
	claudeDir := t.TempDir()
	var out bytes.Buffer

	d := agentTestDeps(dir)
	d.Print = &out
	d.HarnessInPATH = func(h agentsetup.Harness, environ map[string]string) bool {
		return h == agentsetup.HarnessClaudeCode
	}
	d.Environ = func() map[string]string {
		return map[string]string{"CLAUDE_CONFIG_DIR": claudeDir}
	}
	d.AgentRun = func(ctx context.Context, opts agentsetup.Options) error {
		return errCATrustConflict
	}
	d.ResolveYesNo = func(a prompt.Asker, flagValue, stored, question, flagName string) (string, error) {
		if stored != "" {
			return stored, nil
		}
		if flagName == "--agent-setup" {
			return "yes", nil
		}
		if flagValue != "" {
			return flagValue, nil
		}
		return "yes", nil
	}

	err := Run(context.Background(), Flags{Autostart: "yes"}, d)
	if err == nil {
		t.Fatal("Run: want error (ca-trust conflict), got nil")
	}
	if !errors.Is(err, errCATrustConflict) {
		t.Fatalf("error = %v; want errCATrustConflict", err)
	}
	output := out.String()
	if !strings.Contains(output, "https://localhost:8443/mcp") {
		t.Fatalf("step 15 did not run; endpoint not printed; output = %q", output)
	}
}

func TestBootstrapSuggestsSSO(t *testing.T) {
	dir := t.TempDir()
	awsDir := filepath.Join(dir, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	configContent := `[profile alpha]
sso_start_url = https://my-sso.awsapps.com/start
sso_region = us-east-1

[profile beta]
sso_session = my-session

[sso-session my-session]
sso_start_url = https://my-sso.awsapps.com/start
sso_region = us-east-1
`
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(configContent), 0o600); err != nil {
		t.Fatal(err)
	}

	azDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(azDir, "az"), []byte("#!/bin/sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	gcloudDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(gcloudDir, "gcloud"), []byte("#!/bin/sh"), 0o755); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	d := agentTestDeps(dir)
	d.Home = func() string { return dir }
	d.Print = &out
	d.Environ = func() map[string]string {
		return map[string]string{"PATH": azDir + ":" + gcloudDir}
	}

	as := &agentRunState{}
	s := &State{Instance: instance.Default(), Out: stepline.New(io.Discard), Home: dir}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "info aws profile alpha found") {
		t.Errorf("output missing 'info aws profile alpha found'; got:\n%s", output)
	}
	if !strings.Contains(output, "info aws profile beta found") {
		t.Errorf("output missing 'info aws profile beta found'; got:\n%s", output)
	}
	if !strings.Contains(output, "info az cli found; not supported in this version") {
		t.Errorf("output missing az unsupported line; got:\n%s", output)
	}
	if !strings.Contains(output, "info gcloud cli found; not supported in this version") {
		t.Errorf("output missing gcloud unsupported line; got:\n%s", output)
	}
}

func TestBootstrapNoSSO(t *testing.T) {
	dir := t.TempDir()
	awsDir := filepath.Join(dir, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	configContent := `[profile plain]
region = us-east-1
`
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(configContent), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	d := agentTestDeps(dir)
	d.Home = func() string { return dir }
	d.Print = &out
	d.Environ = func() map[string]string {
		return map[string]string{"PATH": t.TempDir()}
	}

	as := &agentRunState{}
	s := &State{Instance: instance.Default(), Out: stepline.New(io.Discard), Home: dir}

	if err := d.printEndpoint(context.Background(), s, as); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}

	output := out.String()
	if strings.Contains(output, "info aws profile") {
		t.Errorf("output has aws profile suggestion but no SSO profiles; got:\n%s", output)
	}
	if strings.Contains(output, "info az cli found") {
		t.Errorf("output has az line but az not in PATH; got:\n%s", output)
	}
	if strings.Contains(output, "info gcloud cli found") {
		t.Errorf("output has gcloud line but gcloud not in PATH; got:\n%s", output)
	}
}

func TestNextPrintsInstanceEndpoint(t *testing.T) {
	var buf bytes.Buffer
	d := Deps{Print: &buf}
	s := &State{Instance: instance.Names{Name: "sag-e2e", Port: 18443}, Out: stepline.New(io.Discard)}
	if err := d.printEndpoint(context.Background(), s, &agentRunState{}); err != nil {
		t.Fatalf("printEndpoint: %v", err)
	}
	if first := strings.SplitN(buf.String(), "\n", 2)[0]; first != "https://localhost:18443/mcp" {
		t.Errorf("endpoint line = %q; want https://localhost:18443/mcp", first)
	}
}
