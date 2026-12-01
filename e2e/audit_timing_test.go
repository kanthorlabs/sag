//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	timingSub      = "ac36"
	timingResource = "ac36"
	timingSQL      = "SELECT 1 AS n"
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC36",
		Phase:  harness.PhaseSequential,
		Agents: []harness.AgentSpec{{Sub: timingSub, Name: "AC36"}},
		Resources: []harness.ResourceSpec{{
			Name:   timingResource,
			Agents: []string{timingSub},
		}},
		Run: AC36_AuditTiming,
	})
}

func AC36_AuditTiming(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := env.Client(ctx, harness.ContainerSAG, timingSub)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	before := readAuditRecords(ctx, t, env)

	res1 := callTimingQuery(ctx, t, session, timingResource, timingSQL)
	if res1.IsError {
		t.Fatalf("first sql_query: %+v", res1)
	}

	res2 := callTimingQuery(ctx, t, session, timingResource, timingSQL)
	if res2.IsError {
		t.Fatalf("second sql_query: %+v", res2)
	}

	after := readAuditRecords(ctx, t, env)
	added := after[len(before):]
	if len(added) != 2 {
		t.Fatalf("audit records added = %d; want 2", len(added))
	}

	var recs []map[string]any
	for _, raw := range added {
		var rec map[string]any
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("audit line: %v", err)
		}
		recs = append(recs, rec)
	}

	for i, rec := range recs {
		sid, ok := rec["session_id"].(string)
		if !ok || sid == "" {
			t.Fatalf("record %d: session_id = %v; want non-empty string", i, rec["session_id"])
		}
		tm, ok := rec["timing_ms"].(map[string]any)
		if !ok {
			t.Fatalf("record %d: timing_ms is not an object: %v", i, rec["timing_ms"])
		}
		for _, key := range []string{"acquire", "validate", "execute", "encode"} {
			v, ok := tm[key].(float64)
			if !ok {
				t.Fatalf("record %d: timing_ms.%s = %v; want number", i, key, tm[key])
			}
			if v < 0 {
				t.Fatalf("record %d: timing_ms.%s = %v; want >= 0", i, key, v)
			}
		}
		if tm["execute"].(float64) <= 0 {
			t.Fatalf("record %d: timing_ms.execute = %v; want > 0", i, tm["execute"])
		}
		if _, ok := rec["conn_new"].(bool); !ok {
			t.Fatalf("record %d: conn_new = %v; want bool", i, rec["conn_new"])
		}
	}

	if recs[0]["session_id"] != recs[1]["session_id"] {
		t.Fatalf("session_id differs between calls: %v != %v", recs[0]["session_id"], recs[1]["session_id"])
	}

	if recs[1]["conn_new"] != false {
		t.Fatalf("second call conn_new = %v; want false (pool reuses connection)", recs[1]["conn_new"])
	}
}

func callTimingQuery(ctx context.Context, t *testing.T, session *mcp.ClientSession, resource, stmt string) *mcp.CallToolResult {
	t.Helper()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "sql_query",
		Arguments: map[string]any{"resource": resource, "sql": stmt},
	})
	if err != nil {
		t.Fatalf("sql_query: %v", err)
	}
	return res
}
