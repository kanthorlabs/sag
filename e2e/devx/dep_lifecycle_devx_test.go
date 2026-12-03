//go:build devxe2e

package devx_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func runDependencyStatusVisibility(t *testing.T, ctx context.Context, mcpClient *http.Client, jwt string) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"dependency_status","arguments":{}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dxh.SuiteNames().MCPURL(),
		strings.NewReader(body))
	if err != nil {
		t.Fatalf("LCAC10: build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")

	resp, err := mcpClient.Do(req)
	if err != nil {
		t.Fatalf("LCAC10: call dependency_status: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("LCAC10: read response: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("LCAC10: HTTP %d; want 200; body: %s", resp.StatusCode, raw)
	}

	mcpJSON := extractSSEData(raw)
	var rpc struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent struct {
				Dependencies []struct {
					Name string `json:"name"`
				} `json:"dependencies"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(mcpJSON), &rpc); err != nil {
		t.Fatalf("LCAC10: parse response: %v; body: %s", err, raw)
	}
	if rpc.Result.IsError {
		msg := errorText(rpc.Result.Content)
		t.Fatalf("LCAC10: dependency_status error: %s", msg)
	}
	for _, dep := range rpc.Result.StructuredContent.Dependencies {
		if dep.Name == "dp29-bastion" {
			return
		}
	}
	t.Fatalf("LCAC10: dp29-bastion not in dependencies: %v", rpc.Result.StructuredContent.Dependencies)
}

func runDependencyRefreshErrors(t *testing.T, ctx context.Context, mcpClient *http.Client, jwt string) {
	t.Helper()
	callRefresh := func(name string) (isErr bool, content string) {
		t.Helper()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"dependency_refresh","arguments":{"name":%q}}}`, name)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, dxh.SuiteNames().MCPURL(),
			strings.NewReader(body))
		if err != nil {
			t.Fatalf("LCAC11: build request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+jwt)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
		resp, err := mcpClient.Do(req)
		if err != nil {
			t.Fatalf("LCAC11: call dependency_refresh %q: %v", name, err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("LCAC11: read response: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("LCAC11: HTTP %d; want 200; body: %s", resp.StatusCode, raw)
		}
		mcpJSON := extractSSEData(raw)
		var rpc struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(mcpJSON), &rpc); err != nil {
			t.Fatalf("LCAC11: parse response: %v; body: %s", err, raw)
		}
		return rpc.Result.IsError, errorText(rpc.Result.Content)
	}

	isErr, content := callRefresh("no-such-dep")
	if !isErr {
		t.Fatal("LCAC11: dependency_refresh no-such-dep: want error, got success")
	}
	if !strings.Contains(content, "not_found") {
		t.Fatalf("LCAC11: dependency_refresh no-such-dep error code: got %q; want not_found", content)
	}

	isErr2, content2 := callRefresh("dp29-bastion")
	if isErr2 {
		t.Fatalf("LCAC11: dependency_refresh dp29-bastion: unexpected error: %s", content2)
	}
}

func extractSSEData(raw []byte) string {
	s := string(raw)
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "data: ") {
			return strings.TrimPrefix(line, "data: ")
		}
	}
	return strings.TrimSpace(s)
}

func errorText(content []struct {
	Text string `json:"text"`
}) string {
	if len(content) == 0 {
		return ""
	}
	return content[0].Text
}
