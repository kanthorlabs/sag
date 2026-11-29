//go:build e2e

package e2e

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	viewSub             = "ac18"
	viewResource        = "ac18"
	viewDatabase        = "sag_e2e"
	viewSelectStmt      = "SELECT * FROM v"
	viewUnavailableCode = "resource_unavailable"
	viewRowCount        = 5
)

var blockedInsertPattern = regexp.MustCompile(
	`ERROR:\s+cannot execute INSERT in a read-only transaction\r?\n[^\n]*CONTEXT:\s+` +
		regexp.QuoteMeta(`SQL statement "INSERT INTO public.ac18_t VALUES (18001, 'ac18_write')"`),
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC18",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: viewSub, Name: "AC18"}},
		Resources: []harness.ResourceSpec{{
			Name:       viewResource,
			Containers: []string{harness.ContainerSAG},
			Database:   viewDatabase,
			Agents:     []string{viewSub},
		}},
		Fixture: "CREATE TABLE public.ac18_t (id int PRIMARY KEY, v text); " +
			"INSERT INTO public.ac18_t SELECT g, 'v' || g FROM generate_series(1, 5) g; " +
			"CREATE FUNCTION public.f_insert() RETURNS SETOF public.ac18_t LANGUAGE plpgsql VOLATILE AS " +
			"$$BEGIN INSERT INTO public.ac18_t VALUES (18001, 'ac18_write'); RETURN QUERY SELECT * FROM public.ac18_t; END$$; " +
			"CREATE VIEW public.v AS SELECT * FROM public.f_insert()",
		Run: runViewWriteBlocked,
	})
}

type viewQueryError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type viewTableState struct {
	Rows     int64
	Checksum string
}

func expectedViewState() viewTableState {
	sum := md5.Sum([]byte("(1,v1)|(2,v2)|(3,v3)|(4,v4)|(5,v5)"))
	return viewTableState{Rows: viewRowCount, Checksum: hex.EncodeToString(sum[:])}
}

func readViewTableState(ctx context.Context, t *testing.T, env harness.Env) viewTableState {
	t.Helper()
	conn, err := harness.ConnectDB(ctx, env.Postgres(env.Major()), viewDatabase)
	if err != nil {
		t.Fatalf("connect %s: %v", viewDatabase, err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	var s viewTableState
	err = conn.QueryRow(ctx,
		"SELECT count(*), md5(coalesce(string_agg(t::text, '|' ORDER BY t::text), '')) FROM public.ac18_t t",
	).Scan(&s.Rows, &s.Checksum)
	if err != nil {
		t.Fatalf("state of ac18_t: %v", err)
	}
	return s
}

func queryViewResult(ctx context.Context, t *testing.T, session *mcp.ClientSession) (viewQueryError, string) {
	t.Helper()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "sql_query",
		Arguments: map[string]any{"resource": viewResource, "sql": viewSelectStmt},
	})
	if err != nil {
		t.Fatalf("sql_query %q: %v", viewSelectStmt, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("sql_query %q returned %d content items; want 1", viewSelectStmt, len(res.Content))
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("sql_query %q content is %T", viewSelectStmt, res.Content[0])
	}
	if !res.IsError {
		t.Fatalf("sql_query %q returned a result; want an error: %s", viewSelectStmt, tc.Text)
	}
	var out viewQueryError
	if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
		t.Fatalf("sql_query %q error %q: %v", viewSelectStmt, tc.Text, err)
	}
	return out, tc.Text
}

func runViewWriteBlocked(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	want := expectedViewState()
	if before := readViewTableState(ctx, t, env); before != want {
		t.Fatalf("ac18_t before the request = %+v; want %+v", before, want)
	}

	session, err := env.Client(ctx, harness.ContainerSAG, viewSub)
	if err != nil {
		t.Fatalf("MCP client: %v", err)
	}
	defer session.Close()

	start := time.Now()
	deadline := start.Add(70 * time.Second)
	got, text := queryViewResult(ctx, t, session)
	for got.Code == viewUnavailableCode {
		if time.Now().After(deadline) {
			t.Fatalf("resource %s is not served after 70 s", viewResource)
		}
		time.Sleep(2 * time.Second)
		got, text = queryViewResult(ctx, t, session)
	}

	wantErr := viewQueryError{Code: "upstream_error", Message: "upstream error, SQLSTATE 25006"}
	if got != wantErr {
		t.Errorf("sql_query %q = %s; want %+v", viewSelectStmt, text, wantErr)
	}

	if after := readViewTableState(ctx, t, env); after != want {
		t.Errorf("ac18_t after the request = %+v; want %+v", after, want)
	}

	logs, err := env.Postgres(env.Major()).Logs(ctx, start.Add(-time.Second))
	if err != nil {
		t.Fatalf("PostgreSQL logs: %v", err)
	}
	if !blockedInsertPattern.MatchString(logs) {
		t.Errorf("PostgreSQL log has no read-only rejection of the INSERT in f_insert; want a match of %s in:\n%s", blockedInsertPattern, logs)
	}
}
