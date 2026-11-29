//go:build e2e

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	singleStmtSub      = "ac06"
	singleStmtResource = "ac06"
	singleStmtDatabase = "sag_ac06"
	singleStmtRowCount = 5
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC06",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: singleStmtSub, Name: "AC06"}},
		Resources: []harness.ResourceSpec{{
			Name:       singleStmtResource,
			Containers: []string{harness.ContainerConformance},
			Database:   singleStmtDatabase,
			Agents:     []string{singleStmtSub},
		}},
		Fixture: "CREATE TABLE ac06_t (id int PRIMARY KEY); INSERT INTO ac06_t SELECT generate_series(1, 5)",
		Run:     runSingleStatement,
	})
}

func runSingleStatement(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	before := conformanceTableState(ctx, t, env, singleStmtDatabase, "ac06_t")
	if before.Rows != singleStmtRowCount {
		t.Fatalf("ac06_t has %d rows before the test, want %d", before.Rows, singleStmtRowCount)
	}

	session, err := env.Client(ctx, harness.ContainerConformance, singleStmtSub)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	conformanceExpectCount(ctx, t, session, singleStmtResource, "SELECT count(*) FROM ac06_t", singleStmtRowCount)
	conformanceExpectError(ctx, t, session, singleStmtResource, "SELECT 1; DELETE FROM ac06_t", "upstream_error", "upstream error, SQLSTATE 42601")

	after := conformanceTableState(ctx, t, env, singleStmtDatabase, "ac06_t")
	if after != before {
		t.Fatalf("ac06_t changed: before %+v, after %+v", before, after)
	}
}
