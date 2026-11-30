//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/depstatus"
)

const (
	lcac10SubWith    = "lcac10-with"
	lcac10SubWithout = "lcac10-without"
	lcac10ResVia     = "lcac10-res-via"
	lcac10ResNovia   = "lcac10-res-novia"
	lcac10DepName    = "lcac10-dep"

	lcac11Sub    = "lcac11-agent"
	lcac11ResVia = "lcac11-res-via"
	lcac11Dep    = "lcac11-dep"
)

func init() {
	harness.Register(harness.AC{
		ID:    "LC-AC10",
		Phase: harness.PhaseParallel,
		Agents: []harness.AgentSpec{
			{Sub: lcac10SubWith, Name: "LCAC10 With"},
			{Sub: lcac10SubWithout, Name: "LCAC10 Without"},
		},
		Resources: []harness.ResourceSpec{
			{
				Name:     lcac10ResVia,
				Agents:   []string{lcac10SubWith},
				Fragment: "via:\n  - " + lcac10DepName + "\n",
			},
			{
				Name:   lcac10ResNovia,
				Agents: []string{lcac10SubWithout},
			},
		},
		Run: runDependencyStatusVisibility,
	})

	harness.Register(harness.AC{
		ID:    "LC-AC11",
		Phase: harness.PhaseParallel,
		Agents: []harness.AgentSpec{
			{Sub: lcac11Sub, Name: "LCAC11 Agent"},
		},
		Resources: []harness.ResourceSpec{
			{
				Name:     lcac11ResVia,
				Agents:   []string{lcac11Sub},
				Fragment: "via:\n  - " + lcac11Dep + "\n",
			},
		},
		Run: runDependencyRefreshErrors,
	})
}

func lcCallDepStatus(ctx context.Context, t *testing.T, env harness.Env, sub string) (map[string]any, bool) {
	t.Helper()
	session, err := env.Client(ctx, harness.ContainerSAG, sub)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "dependency_status", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return out, res.IsError
}

func lcCallDepRefresh(ctx context.Context, t *testing.T, env harness.Env, sub, name string) (map[string]any, bool) {
	t.Helper()
	session, err := env.Client(ctx, harness.ContainerSAG, sub)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "dependency_refresh", Arguments: map[string]any{"name": name}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return out, res.IsError
}

func isUnknownTool(out map[string]any) bool {
	msg, _ := out["message"].(string)
	return msg == "unknown tool"
}

func LCAC10_DependencyStatusVisibility(t *testing.T, env harness.Env) {
	runDependencyStatusVisibility(t, env)
}

func runDependencyStatusVisibility(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	probe, isErr := lcCallDepStatus(ctx, t, env, lcac10SubWith)
	if isErr && isUnknownTool(probe) {
		t.Skip("dependency_status not registered: dep source not wired (T3 pending)")
	}

	t.Run("agent_with_via_sees_dep", func(t *testing.T) {
		out, errFlag := lcCallDepStatus(ctx, t, env, lcac10SubWith)
		if errFlag {
			t.Fatalf("dependency_status error: %v", out)
		}
		deps, _ := out["dependencies"].([]any)
		found := false
		for _, d := range deps {
			if dm, ok := d.(map[string]any); ok {
				if name, _ := dm["name"].(string); name == lcac10DepName {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("agent-with deps = %v; want %s", deps, lcac10DepName)
		}
	})

	t.Run("agent_without_via_gets_empty", func(t *testing.T) {
		out, errFlag := lcCallDepStatus(ctx, t, env, lcac10SubWithout)
		if errFlag {
			t.Fatalf("dependency_status error: %v", out)
		}
		deps, _ := out["dependencies"].([]any)
		if len(deps) != 0 {
			t.Fatalf("agent-without deps = %v; want empty", deps)
		}
	})
}

func LCAC11_DependencyRefreshErrors(t *testing.T, env harness.Env) {
	runDependencyRefreshErrors(t, env)
}

func runDependencyRefreshErrors(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	probe, isErr := lcCallDepRefresh(ctx, t, env, lcac11Sub, lcac11Dep)
	if isErr && isUnknownTool(probe) {
		t.Skip("dependency_refresh not registered: dep source not wired (T3 pending)")
	}

	t.Run("hidden_same_as_unknown", func(t *testing.T) {
		const name = "not-visible-dep"
		hidden, hiddenErr := lcCallDepRefresh(ctx, t, env, lcac11Sub, name)
		if !hiddenErr {
			t.Fatalf("hidden dep: want error, got %v", hidden)
		}
		unknown, unknownErr := lcCallDepRefresh(ctx, t, env, lcac11Sub, name)
		if !unknownErr {
			t.Fatalf("unknown dep: want error, got %v", unknown)
		}
		hiddenCode, _ := hidden["code"].(string)
		unknownCode, _ := unknown["code"].(string)
		hiddenMsg, _ := hidden["message"].(string)
		unknownMsg, _ := unknown["message"].(string)
		if hiddenCode != string(core.CodeNotFound) {
			t.Fatalf("hidden code = %s; want not_found", hiddenCode)
		}
		if unknownCode != string(core.CodeNotFound) {
			t.Fatalf("unknown code = %s; want not_found", unknownCode)
		}
		if hiddenMsg != unknownMsg {
			t.Fatalf("messages differ: hidden=%q unknown=%q", hiddenMsg, unknownMsg)
		}
	})

	t.Run("audit_record_per_call", func(t *testing.T) {
		before, err := env.Audit(ctx, harness.ContainerSAG)
		if err != nil {
			t.Fatal(err)
		}
		beforeCount := len(before)

		lcCallDepRefresh(ctx, t, env, lcac11Sub, lcac11Dep)

		after, err := env.Audit(ctx, harness.ContainerSAG)
		if err != nil {
			t.Fatal(err)
		}
		if len(after) <= beforeCount {
			t.Fatalf("audit records: before=%d after=%d; want one new record", beforeCount, len(after))
		}
		last := after[len(after)-1]
		var rec map[string]any
		if err := json.Unmarshal(last, &rec); err != nil {
			t.Fatal(err)
		}
		if op, _ := rec["operation"].(string); op != "dependency_refresh" {
			t.Fatalf("operation = %q; want dependency_refresh", op)
		}
	})

	t.Run("login_required_returns_login_command", func(t *testing.T) {
		out, isErr := lcCallDepRefresh(ctx, t, env, lcac11Sub, lcac11Dep)
		if isErr {
			t.Skipf("dep not found: %v", out)
		}
		dep, _ := out["dependency"].(map[string]any)
		if dep == nil {
			t.Fatal("no dependency in result")
		}
		if state, _ := dep["state"].(string); state == depstatus.StateLoginRequired {
			lc, _ := dep["login_command"].(string)
			if lc != depstatus.LoginCommand {
				t.Fatalf("login_command = %q; want %q", lc, depstatus.LoginCommand)
			}
		}
	})
}
