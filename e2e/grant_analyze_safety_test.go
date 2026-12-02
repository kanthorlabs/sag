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
	grantSafetySub = "ac42"
	grantSafetyRes = "ac42"
)

func init() {
	harness.Register(harness.AC{
		ID:    "AC42",
		Phase: harness.PhaseParallel,
		Agents: []harness.AgentSpec{
			{Sub: grantSafetySub, Name: "AC42"},
		},
		Resources: []harness.ResourceSpec{{
			Name:       grantSafetyRes,
			Containers: []string{harness.ContainerSAG},
			Database:   viewDatabase,
			Agents:     []string{grantSafetySub},
			Fragment:   "grants: [explain-analyze]\n",
		}},
		Fixture: "CREATE TABLE IF NOT EXISTS public.ac42_t (id int PRIMARY KEY, v text); " +
			"INSERT INTO public.ac42_t SELECT g, 'v' || g FROM generate_series(1, 5) g ON CONFLICT DO NOTHING; " +
			"CREATE OR REPLACE FUNCTION public.f_ac42_insert() RETURNS SETOF public.ac42_t LANGUAGE plpgsql VOLATILE AS " +
			"$$BEGIN INSERT INTO public.ac42_t VALUES (42001, 'ac42_write'); RETURN QUERY SELECT * FROM public.ac42_t; END$$; " +
			"CREATE OR REPLACE VIEW public.ac42_v AS SELECT * FROM public.f_ac42_insert()",
		Run: AC42_GrantAnalyzeSafety,
	})
}

func AC42_GrantAnalyzeSafety(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	session, err := env.Client(ctx, harness.ContainerSAG, grantSafetySub)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	defer session.Close()

	start := time.Now()
	deadline := start.Add(70 * time.Second)
	var checkResult struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	probe := func() bool {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "sql_query",
			Arguments: map[string]any{
				"resource":        grantSafetyRes,
				"sql":             "EXPLAIN ANALYZE SELECT 1",
				"timeout_seconds": 5,
			},
		})
		if err != nil {
			t.Fatalf("sql_query probe: %v", err)
		}
		text := conformanceText(res)
		if err := json.Unmarshal([]byte(text), &checkResult); err != nil {
			return false
		}
		return checkResult.Code != "resource_unavailable"
	}
	for !probe() {
		if time.Now().After(deadline) {
			t.Fatalf("resource %s not served after 70 s", grantSafetyRes)
		}
		time.Sleep(2 * time.Second)
	}

	t.Run("timeout", func(t *testing.T) {
		longSQL := "EXPLAIN ANALYZE SELECT count(*) FROM generate_series(1, 100000000)"
		start := time.Now()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "sql_query",
			Arguments: map[string]any{
				"resource":        grantSafetyRes,
				"sql":             longSQL,
				"timeout_seconds": 1,
			},
		})
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("sql_query %q: %v", longSQL, err)
		}
		if !res.IsError {
			t.Fatalf("sql_query %q: want error, got success", longSQL)
		}
		var out conformanceToolError
		if err := json.Unmarshal([]byte(conformanceText(res)), &out); err != nil {
			t.Fatalf("parse result: %v", err)
		}
		if out.Code != "timeout" {
			t.Fatalf("sql_query %q code = %q; want timeout", longSQL, out.Code)
		}
		if elapsed > 3*time.Second {
			t.Fatalf("sql_query %q took %v; want under 3 s", longSQL, elapsed)
		}
	})

	t.Run("upstream_error from view", func(t *testing.T) {
		want := expectedViewState()
		before := readViewTableState(ctx, t, env)
		if before != want {
			t.Fatalf("ac42_t before EXPLAIN ANALYZE = %+v; want %+v", before, want)
		}

		res, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "sql_query",
			Arguments: map[string]any{
				"resource": grantSafetyRes,
				"sql":      "EXPLAIN ANALYZE SELECT * FROM ac42_v",
			},
		})
		if err != nil {
			t.Fatalf("sql_query EXPLAIN ANALYZE SELECT * FROM ac42_v: %v", err)
		}
		if !res.IsError {
			t.Fatalf("EXPLAIN ANALYZE SELECT * FROM ac42_v: want error, got success: %s", conformanceText(res))
		}
		var out conformanceToolError
		if err := json.Unmarshal([]byte(conformanceText(res)), &out); err != nil {
			t.Fatalf("parse result: %v", err)
		}
		if out.Code != "upstream_error" {
			t.Fatalf("code = %q; want upstream_error", out.Code)
		}
		wantMsg := "upstream error, SQLSTATE 25006"
		if out.Message != wantMsg {
			t.Fatalf("message = %q; want %q", out.Message, wantMsg)
		}

		after := readViewTableState(ctx, t, env)
		if after != want {
			t.Fatalf("ac42_t after EXPLAIN ANALYZE = %+v; want %+v", after, want)
		}
	})
}
