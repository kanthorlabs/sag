//go:build devxe2e

package devx_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func runRestartUsesStoredToken(t *testing.T, ctx context.Context, client *http.Client, jwt, caPath string, oidcCalls *atomic.Int64) {
	t.Helper()
	before := oidcCalls.Load()
	if before < 1 {
		t.Fatal("LCAC15: the daemon did not renew the expired access token before the restart")
	}
	if out, err := runSAGOutput(t, ctx, "service", "stop"); err != nil {
		t.Fatalf("LCAC15: service stop: %v\n%s", err, out)
	}
	if out, err := runSAGOutput(t, ctx, "service", "start"); err != nil {
		t.Fatalf("LCAC15: service start: %v\n%s", err, out)
	}
	if err := healthzOK(ctx, caPath); err != nil {
		t.Fatalf("LCAC15: healthz after restart: %v", err)
	}
	deadline := time.Now().Add(90 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		if lastErr = selectOneThroughDependency(ctx, client, jwt); lastErr == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if lastErr != nil {
		t.Fatalf("LCAC15: SELECT 1 after restart: %v", lastErr)
	}
	if after := oidcCalls.Load(); after != before {
		t.Fatalf("LCAC15: CreateToken calls = %d after restart; want %d, so the restart did not use the stored token", after, before)
	}
}

func selectOneThroughDependency(ctx context.Context, client *http.Client, jwt string) error {
	body := `{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"sql_query","arguments":{"resource":"dp29-db","sql":"SELECT 1 AS n"}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dxh.SuiteNames().MCPURL(), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	payload := string(raw)
	for _, line := range strings.Split(payload, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "data: ") {
			payload = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	var rpc struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				Rows [][]any `json:"rows"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(payload)), &rpc); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	if rpc.Result.IsError {
		return fmt.Errorf("tool error")
	}
	rows := rpc.Result.StructuredContent.Rows
	if len(rows) != 1 || len(rows[0]) != 1 || fmt.Sprint(rows[0][0]) != "1" {
		return fmt.Errorf("rows = %v; want [[1]]", rows)
	}
	return nil
}
