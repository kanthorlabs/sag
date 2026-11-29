//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	allowlistSub          = "ac14"
	allowlistResource     = "ac14"
	allowlistDatabase     = "sag_ac14"
	lockingProbeAlias     = "ac14_probe_5e1"
	lockingQuery          = "SELECT * FROM ac14_t AS " + lockingProbeAlias + " FOR UPDATE"
	lockingReason         = "SelectStmt.locking_clause"
	tablesampleProbeAlias = "ac14_probe_9b4"
	tablesampleQuery      = "SELECT * FROM ac14_t AS " + tablesampleProbeAlias + " TABLESAMPLE SYSTEM (50)"
	tablesampleReason     = "node:RangeTableSample"
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC14",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: allowlistSub, Name: "AC14"}},
		Resources: []harness.ResourceSpec{{
			Name:       allowlistResource,
			Containers: []string{harness.ContainerSAG},
			Database:   allowlistDatabase,
			Agents:     []string{allowlistSub},
		}},
		Fixture: "CREATE TABLE ac14_t (id int)",
		Run:     runFieldAllowlist,
	})
}

func runFieldAllowlist(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := env.Client(ctx, harness.ContainerSAG, allowlistSub)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	start := time.Now()
	deadline := start.Add(70 * time.Second)
	reasons := map[string]string{}
	for _, c := range []struct{ text, reason string }{{lockingQuery, lockingReason}, {tablesampleQuery, tablesampleReason}} {
		for {
			res := conformanceQuery(ctx, t, session, allowlistResource, c.text)
			if !res.IsError {
				t.Fatalf("sql_query %q: no error result: %s", c.text, conformanceText(res))
			}
			var te conformanceToolError
			if err := json.Unmarshal([]byte(conformanceText(res)), &te); err != nil {
				t.Fatalf("sql_query %q: error text: %v", c.text, err)
			}
			if te.Code == "resource_unavailable" && time.Now().Before(deadline) {
				time.Sleep(2 * time.Second)
				continue
			}
			if te.Code != "query_rejected" || te.Message != rejectionMessage(c.reason) {
				t.Fatalf("sql_query %q: error %+v, want code query_rejected and message %q", c.text, te, rejectionMessage(c.reason))
			}
			reasons[te.RequestID] = c.reason
			break
		}
	}
	assertAuditReasons(ctx, t, env, harness.ContainerSAG, reasons)

	logs, err := env.Postgres(env.Major()).Logs(ctx, start.Add(-time.Second))
	if err != nil {
		t.Fatalf("PostgreSQL logs: %v", err)
	}
	for _, marker := range []string{lockingProbeAlias, tablesampleProbeAlias} {
		if strings.Contains(logs, marker) {
			t.Fatalf("PostgreSQL log holds %q; the rejected statement reached the server:\n%s", marker, logs)
		}
	}
}
