//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
	"github.com/kanthorlabs/sag/internal/core"
)

const (
	tlsSub             = "ac10"
	strictTLS          = "strict"
	skipTLS            = "skip"
	preflightWarning   = "resource preflight warning"
	preflightFailed    = "resource preflight failed"
	tlsHandshakeFailed = "preflight TLS handshake failed"
)

var preflightResultMessages = []string{"resource served", "resource preflight refused", "resource preflight failed"}

func init() {
	harness.Register(harness.AC{
		ID:     "AC10",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: tlsSub, Name: "AC10"}},
		Resources: []harness.ResourceSpec{
			{
				Name:       strictTLS,
				Containers: []string{harness.ContainerSAG},
				TLS:        core.TLSVerifyFull,
				NoTLSCA:    true,
				Agents:     []string{tlsSub},
			},
			{
				Name:       skipTLS,
				Containers: []string{harness.ContainerSAG},
				TLS:        core.TLSInsecureSkipVerify,
				NoTLSCA:    true,
				Agents:     []string{tlsSub},
			},
		},
		Run: runTLSVerifyFull,
	})
}

type preflightLogLine struct {
	Msg      string `json:"msg"`
	Resource string `json:"resource"`
	Cause    string `json:"cause"`
}

func runTLSVerifyFull(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	strict, err := env.Exec(ctx, harness.ContainerSAG, "sag", "resource", "test", strictTLS)
	if err != nil {
		t.Fatalf("podman exec sag resource test %s: %v", strictTLS, err)
	}
	if strict.ExitCode == 0 {
		t.Fatalf("sag resource test %s exited 0 with verify-full and an unknown CA; output %q", strictTLS, strict.Stdout+strict.Stderr)
	}
	if !strings.Contains(strict.Stdout, tlsHandshakeFailed) {
		t.Fatalf("sag resource test %s output %q; want the cause %q", strictTLS, strict.Stdout+strict.Stderr, tlsHandshakeFailed)
	}

	skip, err := env.Exec(ctx, harness.ContainerSAG, "sag", "resource", "test", skipTLS)
	if err != nil {
		t.Fatalf("podman exec sag resource test %s: %v", skipTLS, err)
	}
	if skip.ExitCode != 0 || strings.Count(skip.Stdout, "warning: ") != 1 {
		t.Fatalf("sag resource test %s exited %d; output %q; want exit 0 with exactly one warning", skipTLS, skip.ExitCode, skip.Stdout+skip.Stderr)
	}

	names := listTLSResources(ctx, t, env)
	if !slices.Contains(names, skipTLS) || slices.Contains(names, strictTLS) {
		t.Fatalf("list_resources = %v; want %s and no %s", names, skipTLS, strictTLS)
	}

	logs, err := env.Logs(ctx, harness.ContainerSAG)
	if err != nil {
		t.Fatalf("podman logs: %v", err)
	}
	skipRuns, skipWarnings, _ := preflightRunStats(logs, skipTLS)
	if skipRuns < 1 {
		t.Fatalf("daemon log has no preflight result for %s:\n%s", skipTLS, logs)
	}
	for i, n := range skipWarnings {
		if n != 1 {
			t.Fatalf("preflight run %d of %s logged %d warnings; want exactly one:\n%s", i+1, skipTLS, n, logs)
		}
	}
	strictRuns, strictWarnings, strictServed := preflightRunStats(logs, strictTLS)
	if strictRuns < 1 || slices.ContainsFunc(strictWarnings, func(n int) bool { return n != 0 }) {
		t.Fatalf("daemon log for %s has %d runs with warnings %v; want at least one run and no warning:\n%s", strictTLS, strictRuns, strictWarnings, logs)
	}
	if strictServed {
		t.Fatalf("daemon log serves %s:\n%s", strictTLS, logs)
	}
	if causes := preflightFailureCauses(logs, strictTLS); len(causes) < 1 || slices.ContainsFunc(causes, func(c string) bool { return c != tlsHandshakeFailed }) {
		t.Fatalf("daemon log result causes for %s = %q; want each %q:\n%s", strictTLS, causes, tlsHandshakeFailed, logs)
	}
}

func preflightFailureCauses(logs, resource string) []string {
	var causes []string
	for _, line := range strings.Split(logs, "\n") {
		var l preflightLogLine
		if json.Unmarshal([]byte(line), &l) != nil || l.Resource != resource || !slices.Contains(preflightResultMessages, l.Msg) {
			continue
		}
		if l.Msg != preflightFailed {
			causes = append(causes, l.Msg)
			continue
		}
		causes = append(causes, l.Cause)
	}
	return causes
}

func preflightRunStats(logs, resource string) (int, []int, bool) {
	var warnings []int
	pending := 0
	served := false
	for _, line := range strings.Split(logs, "\n") {
		var l preflightLogLine
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &l) != nil || l.Resource != resource {
			continue
		}
		switch {
		case l.Msg == preflightWarning:
			pending++
		case slices.Contains(preflightResultMessages, l.Msg):
			served = served || l.Msg == preflightResultMessages[0]
			warnings = append(warnings, pending)
			pending = 0
		}
	}
	return len(warnings), warnings, served
}

func listTLSResources(ctx context.Context, t *testing.T, env harness.Env) []string {
	t.Helper()
	session, err := env.Client(ctx, harness.ContainerSAG, tlsSub)
	if err != nil {
		t.Fatalf("MCP client: %v", err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_resources"})
	if err != nil {
		t.Fatalf("list_resources: %v", err)
	}
	if res.IsError {
		t.Fatalf("list_resources returned an error result: %+v", res.Content)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Resources []struct {
			Name string `json:"name"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("list_resources content %s: %v", raw, err)
	}
	var names []string
	for _, r := range out.Resources {
		names = append(names, r.Name)
	}
	return names
}
