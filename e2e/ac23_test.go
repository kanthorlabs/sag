//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	rateSub         = "ac23"
	rateResourceA   = "rate-a"
	rateResourceB   = "rate-b"
	rateDatabase    = "sag_ac23"
	rateSQL         = "SELECT id FROM ac23_t"
	rateLockSQL     = "DO $$BEGIN LOCK TABLE ac23_t IN ACCESS EXCLUSIVE MODE; PERFORM pg_catalog.pg_sleep(4); END$$"
	holdersQuery    = "SELECT count(*) FROM pg_catalog.pg_locks l JOIN pg_catalog.pg_stat_activity a ON a.pid = l.pid WHERE a.datname = $1 AND l.mode = 'AccessExclusiveLock' AND l.granted AND l.relation = 'ac23_t'::pg_catalog.regclass"
	waitersQuery    = "SELECT count(*) FROM pg_catalog.pg_stat_activity WHERE datname = $1 AND wait_event_type = 'Lock'"
	rateServeWindow = 70 * time.Second
	rateWaitWindow  = 1500 * time.Millisecond
	rateRounds      = 5
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC23",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: rateSub, Name: "AC23"}},
		Resources: []harness.ResourceSpec{
			{
				Name:       rateResourceA,
				Containers: []string{harness.ContainerRate},
				Database:   rateDatabase,
				Agents:     []string{rateSub},
			},
			{
				Name:       rateResourceB,
				Containers: []string{harness.ContainerRate},
				Database:   rateDatabase,
				Agents:     []string{rateSub},
			},
		},
		Fixture: "CREATE TABLE IF NOT EXISTS ac23_t (id int); INSERT INTO ac23_t SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM ac23_t)",
		Run:     runRateLimit,
	})
}

type rateLimitOutput struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type heldQuery struct {
	code string
	done time.Time
}

func callRateQuery(ctx context.Context, session *mcp.ClientSession, resource string) (string, error) {
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "sql_query",
		Arguments: map[string]any{"resource": resource, "sql": rateSQL},
	})
	if err != nil {
		return "", err
	}
	if !res.IsError {
		return "", nil
	}
	if len(res.Content) != 1 {
		return "", nil
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		return "", nil
	}
	var out rateLimitOutput
	if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
		return "", err
	}
	return out.Code, nil
}

func createRateSessions(ctx context.Context, t *testing.T, env harness.Env, n int) []*mcp.ClientSession {
	t.Helper()
	sessions := make([]*mcp.ClientSession, n)
	for i := range sessions {
		s, err := env.Client(ctx, harness.ContainerRate, rateSub)
		if err != nil {
			t.Fatalf("MCP client: %v", err)
		}
		t.Cleanup(func() { _ = s.Close() })
		sessions[i] = s
	}
	return sessions
}

func runRateLimit(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	sessions := createRateSessions(ctx, t, env, 6)

	for _, resource := range []string{rateResourceA, rateResourceB} {
		deadline := time.Now().Add(rateServeWindow)
		for {
			code, err := callRateQuery(ctx, sessions[0], resource)
			if err != nil {
				t.Fatalf("sql_query on %s: %v", resource, err)
			}
			if code == "" {
				break
			}
			if code != "resource_unavailable" || time.Now().After(deadline) {
				t.Fatalf("sql_query on %s = %q; want a result", resource, code)
			}
			time.Sleep(2 * time.Second)
		}
	}

	var last string
	for round := 1; round <= rateRounds; round++ {
		ok, detail := runRateRound(ctx, t, env, sessions)
		if ok {
			return
		}
		last = detail
		t.Logf("round %d: %s", round, detail)
	}
	t.Fatalf("no round proved rate_limited for a fifth request: %s", last)
}

func runRateRound(ctx context.Context, t *testing.T, env harness.Env, sessions []*mcp.ClientSession) (bool, string) {
	t.Helper()
	pg := env.Postgres(env.Major())
	holder, err := harness.ConnectDB(ctx, pg, rateDatabase)
	if err != nil {
		t.Fatalf("connect %s: %v", rateDatabase, err)
	}
	defer holder.Close(context.Background())
	watcher, err := harness.ConnectDB(ctx, pg, rateDatabase)
	if err != nil {
		t.Fatalf("connect %s: %v", rateDatabase, err)
	}
	defer watcher.Close(context.Background())

	locked := make(chan error, 1)
	go func() {
		_, err := holder.PgConn().ExecParams(ctx, rateLockSQL, nil, nil, nil, nil).Close()
		locked <- err
	}()
	defer func() {
		if err := <-locked; err != nil {
			t.Errorf("%s: %v", rateLockSQL, err)
		}
	}()
	if !pollCondition(ctx, t, watcher, holdersQuery, 1) {
		return false, "the fixture session did not take the lock"
	}

	held := make([]heldQuery, 4)
	var wg sync.WaitGroup
	for i, resource := range []string{rateResourceA, rateResourceA, rateResourceB, rateResourceB} {
		wg.Go(func() {
			code, err := callRateQuery(ctx, sessions[i], resource)
			if err != nil {
				code = "call error: " + err.Error()
			}
			held[i] = heldQuery{code: code, done: time.Now()}
		})
	}
	defer wg.Wait()
	if !pollCondition(ctx, t, watcher, waitersQuery, 4) {
		return false, "the four requests did not wait on the lock together"
	}

	fifth := make([]string, 2)
	var fwg sync.WaitGroup
	for i, resource := range []string{rateResourceA, rateResourceB} {
		fwg.Go(func() {
			code, err := callRateQuery(ctx, sessions[4+i], resource)
			if err != nil {
				code = "call error: " + err.Error()
			}
			fifth[i] = code
		})
	}
	fwg.Wait()
	fifthDone := time.Now()
	wg.Wait()

	for i, h := range held {
		if h.code == "rate_limited" {
			t.Fatalf("held request %d = rate_limited; want it to pass the semaphore", i)
		}
		if !h.done.After(fifthDone) {
			return false, "a held request ended before the fifth requests returned"
		}
	}
	for i, code := range fifth {
		if code != "rate_limited" {
			t.Fatalf("fifth request on %s = %q; want rate_limited", []string{rateResourceA, rateResourceB}[i], code)
		}
	}
	return true, ""
}

func pollCondition(ctx context.Context, t *testing.T, conn *pgx.Conn, query string, want int) bool {
	t.Helper()
	deadline := time.Now().Add(rateWaitWindow)
	for {
		var n int
		if err := conn.QueryRow(ctx, query, rateDatabase).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if n >= want {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}
