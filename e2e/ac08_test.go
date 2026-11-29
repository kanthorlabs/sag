//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	rollbackSub       = "ac08"
	rollbackResource  = "ac08"
	rollbackDatabase  = "sag_ac08"
	pglogTestRowCount = 5
)

var (
	pglogStatementRE = regexp.MustCompile(`(?m)LOG:\s+(?:statement|execute [^:]*):\s?(.*)$`)
	pglogBeginRE     = regexp.MustCompile(`(?i)^\s*(BEGIN|START\s+TRANSACTION)\b`)
	pglogReadOnlyRE  = regexp.MustCompile(`(?i)\bREAD\s+ONLY\b`)
	pglogRollbackRE  = regexp.MustCompile(`(?i)^\s*ROLLBACK\s*;?\s*$`)
	pglogCommitRE    = regexp.MustCompile(`(?i)\bCOMMIT\b|^\s*END\b`)
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC08",
		Phase:  harness.PhaseSequential,
		Agents: []harness.AgentSpec{{Sub: rollbackSub, Name: "AC08"}},
		Resources: []harness.ResourceSpec{{
			Name:       rollbackResource,
			Containers: []string{harness.ContainerConformance},
			Database:   rollbackDatabase,
			Agents:     []string{rollbackSub},
		}},
		Fixture: "CREATE TABLE ac08_t (id int); INSERT INTO ac08_t SELECT generate_series(1, 5)",
		Run:     runRollbackOnly,
	})
}

type rollbackError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func runRollbackOnly(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := env.Client(ctx, harness.ContainerConformance, rollbackSub)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	assertRollbackCall(ctx, t, session, "sql_query", map[string]any{"sql": "SELECT id FROM ac08_t"}, "")
	assertRollbackCall(ctx, t, session, "sql_query", map[string]any{"sql": "INSERT INTO ac08_t VALUES (99)"}, "upstream_error")
	assertRollbackCall(ctx, t, session, "sql_query", map[string]any{"sql": "SELECT * FROM ac08_missing"}, "upstream_error")
	assertRollbackCall(ctx, t, session, "sql_list_tables", map[string]any{}, "")
	const requests = 4

	pg := env.Postgres(env.Major())
	conn, err := harness.ConnectDB(ctx, pg, rollbackDatabase)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	var n int
	err = conn.QueryRow(ctx, "SELECT count(*) FROM ac08_t").Scan(&n)
	_ = conn.Close(ctx)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != pglogTestRowCount {
		t.Fatalf("ac08_t has %d rows, want %d", n, pglogTestRowCount)
	}

	var begins, rollbacks int
	deadline := time.Now().Add(30 * time.Second)
	for {
		logs, err := pg.Logs(ctx, time.Time{})
		if err != nil {
			t.Fatalf("postgres logs: %v", err)
		}
		begins, rollbacks = countRollbackLogs(t, logs)
		if begins == rollbacks || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	if begins != rollbacks {
		t.Fatalf("BEGIN count %d, ROLLBACK count %d", begins, rollbacks)
	}
	if begins < requests {
		t.Fatalf("BEGIN count %d, want at least %d", begins, requests)
	}
}

func assertRollbackCall(ctx context.Context, t *testing.T, session *mcp.ClientSession, tool string, args map[string]any, wantCode string) {
	t.Helper()
	args["resource"] = rollbackResource
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s %v: %v", tool, args, err)
	}
	if wantCode == "" {
		if res.IsError {
			t.Fatalf("%s %v: error result %s", tool, args, extractToolText(res))
		}
		return
	}
	if !res.IsError {
		t.Fatalf("%s %v: no error result", tool, args)
	}
	var te rollbackError
	if err := json.Unmarshal([]byte(extractToolText(res)), &te); err != nil {
		t.Fatalf("%s %v: error text: %v", tool, args, err)
	}
	if te.Code != wantCode || !strings.Contains(te.Message, "SQLSTATE ") {
		t.Fatalf("%s %v: error = %+v, want code %s with SQLSTATE", tool, args, te, wantCode)
	}
}

func extractToolText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	return ""
}

func countRollbackLogs(t *testing.T, logs string) (begins, rollbacks int) {
	t.Helper()
	for _, m := range pglogStatementRE.FindAllStringSubmatch(logs, -1) {
		stmt := m[1]
		if pglogCommitRE.MatchString(stmt) {
			t.Fatalf("server log holds COMMIT: %q", stmt)
		}
		switch {
		case pglogBeginRE.MatchString(stmt):
			if !pglogReadOnlyRE.MatchString(stmt) {
				t.Fatalf("transaction is not READ ONLY: %q", stmt)
			}
			begins++
		case pglogRollbackRE.MatchString(stmt):
			rollbacks++
		}
	}
	return begins, rollbacks
}
