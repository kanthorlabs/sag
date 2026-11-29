//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	pg13Sub      = "ac09"
	pg13Resource = "pg13"
	pg13Major    = 13
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC09",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: pg13Sub, Name: "AC09"}},
		Resources: []harness.ResourceSpec{{
			Name:       pg13Resource,
			Containers: []string{harness.ContainerSAG},
			PGMajor:    pg13Major,
			Agents:     []string{pg13Sub},
		}},
		Run: runRefusesPG13,
	})
}

func runRefusesPG13(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	res, err := env.Exec(ctx, harness.ContainerSAG, "sag", "resource", "test", pg13Resource)
	if err != nil {
		t.Fatalf("podman exec sag resource test %s: %v", pg13Resource, err)
	}
	output := res.Stdout + res.Stderr
	if res.ExitCode == 0 {
		t.Fatalf("sag resource test %s exited 0 on PostgreSQL 13; output %q", pg13Resource, output)
	}
	if !strings.Contains(output, "check version: FAIL") {
		t.Fatalf("sag resource test %s output %q; want a failed version check", pg13Resource, output)
	}

	session, err := env.Client(ctx, harness.ContainerSAG, pg13Sub)
	if err != nil {
		t.Fatalf("MCP client: %v", err)
	}
	defer session.Close()

	list, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_resources"})
	if err != nil {
		t.Fatalf("list_resources: %v", err)
	}
	if list.IsError {
		t.Fatalf("list_resources returned an error result: %+v", list.Content)
	}
	raw, err := json.Marshal(list.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Resources []struct {
			Name string `json:"name"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatalf("list_resources content %s: %v", raw, err)
	}
	for _, r := range listed.Resources {
		if r.Name == pg13Resource {
			t.Fatalf("list_resources = %s; want no %s", raw, pg13Resource)
		}
	}

	query, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "sql_query",
		Arguments: map[string]any{"resource": pg13Resource, "sql": "SELECT 1"},
	})
	if err != nil {
		t.Fatalf("sql_query: %v", err)
	}
	if code := extractErrorCode(query); code != "resource_unavailable" {
		t.Fatalf("sql_query on %s returned code %q (content %+v); want resource_unavailable", pg13Resource, code, query.Content)
	}
}

func extractErrorCode(res *mcp.CallToolResult) string {
	if !res.IsError {
		return ""
	}
	for _, c := range res.Content {
		text, ok := c.(*mcp.TextContent)
		if !ok {
			continue
		}
		var body struct {
			Code string `json:"code"`
		}
		if json.Unmarshal([]byte(text.Text), &body) == nil {
			return body.Code
		}
	}
	return ""
}
