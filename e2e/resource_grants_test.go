//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	grantSub          = "ac37"
	grantNoGrantsRes  = "ac37-no-grants"
	grantWithGrantRes = "ac38"
	explainAnalyzeSQL = "EXPLAIN ANALYZE SELECT 1"
)

func init() {
	harness.Register(harness.AC{
		ID:        "AC37",
		Phase:     harness.PhaseParallel,
		Agents:    []harness.AgentSpec{{Sub: grantSub, Name: "AC37"}},
		Resources: []harness.ResourceSpec{{Name: grantNoGrantsRes, Agents: []string{grantSub}}},
		Run:       AC37_GrantRequiredRejects,
	})
	harness.Register(harness.AC{
		ID:    "AC38",
		Phase: harness.PhaseParallel,
		Agents: []harness.AgentSpec{
			{Sub: "ac38", Name: "AC38"},
		},
		Resources: []harness.ResourceSpec{{
			Name:     grantWithGrantRes,
			Agents:   []string{"ac38"},
			Fragment: "grants: [explain-analyze]\n",
		}},
		Run: AC38_GrantAllowsExplainAnalyze,
	})
	harness.Register(harness.AC{
		ID:    "AC39",
		Phase: harness.PhaseSequential,
		Agents: []harness.AgentSpec{
			{Sub: "ac39", Name: "AC39"},
		},
		Resources: []harness.ResourceSpec{
			{Name: "ac39-no-grant", Agents: []string{"ac39"}},
			{Name: "ac39-with-grant", Agents: []string{"ac39"}, Fragment: "grants: [explain-analyze]\n"},
		},
		Run: AC39_GrantAuditField,
	})
}

func AC37_GrantRequiredRejects(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := env.Client(ctx, harness.ContainerSAG, grantSub)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	res := callAuditQuery(ctx, t, session, grantNoGrantsRes, explainAnalyzeSQL)
	if !res.IsError {
		t.Fatal("EXPLAIN ANALYZE without grant: want error, got success")
	}
	var te conformanceToolError
	if err := json.Unmarshal([]byte(conformanceText(res)), &te); err != nil {
		t.Fatalf("error text: %v", err)
	}
	want := rejectionMessage("grant_required:explain-analyze")
	if te.Code != "query_rejected" || te.Message != want {
		t.Fatalf("error = %+v; want code query_rejected and message %q", te, want)
	}
	assertAuditReasons(ctx, t, env, harness.ContainerSAG, map[string]string{
		te.RequestID: "grant_required:explain-analyze:analyze",
	})
}

func AC38_GrantAllowsExplainAnalyze(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := env.Client(ctx, harness.ContainerSAG, "ac38")
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	res := callAuditQuery(ctx, t, session, grantWithGrantRes, explainAnalyzeSQL)
	if res.IsError {
		t.Fatalf("EXPLAIN ANALYZE with explain-analyze grant: want success: %s", conformanceText(res))
	}

	for _, stmt := range []string{
		"EXPLAIN ANALYZE INSERT INTO t VALUES (1)",
		"EXPLAIN ANALYZE UPDATE t SET a = 1",
		"EXPLAIN ANALYZE DELETE FROM t",
	} {
		r := callAuditQuery(ctx, t, session, grantWithGrantRes, stmt)
		if !r.IsError {
			t.Fatalf("with grants, %q: want error, got success", stmt)
		}
	}
}

func AC39_GrantAuditField(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := env.Client(ctx, harness.ContainerSAG, "ac39")
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	before := readAuditRecords(ctx, t, env)

	callAuditQuery(ctx, t, session, "ac39-no-grant", "SELECT 1")
	callAuditQuery(ctx, t, session, "ac39-with-grant", "SELECT 1")
	callAuditQuery(ctx, t, session, "ac39-with-grant", explainAnalyzeSQL)

	after := readAuditRecords(ctx, t, env)
	added := after[len(before):]
	if len(added) != 3 {
		t.Fatalf("audit records added = %d; want 3", len(added))
	}

	var recs []map[string]any
	for _, raw := range added {
		var rec map[string]any
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("audit line: %v", err)
		}
		recs = append(recs, rec)
	}

	if g, ok := recs[0]["grants"].([]any); !ok || len(g) != 0 {
		t.Fatalf("SELECT on no-grant resource: grants = %v; want []", recs[0]["grants"])
	}
	if g, ok := recs[1]["grants"].([]any); !ok || len(g) != 0 {
		t.Fatalf("SELECT on with-grant resource: grants = %v; want []", recs[1]["grants"])
	}
	if g, ok := recs[2]["grants"].([]any); !ok || len(g) != 1 || g[0] != "explain-analyze" {
		t.Fatalf("EXPLAIN ANALYZE on with-grant resource: grants = %v; want [explain-analyze]", recs[2]["grants"])
	}
}
