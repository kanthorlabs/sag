//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	extSub             = "ac11"
	extResource        = "ext"
	extDatabase        = "sag_ext"
	approvalRecordPath = "/var/lib/sag/approvals/ext.json"
	extServeWindow     = 70 * time.Second
	extRecheckWindow   = 20 * time.Second
	approveHintText    = "to approve, run: sag extension approve ext"
	invalidApprovalMsg = "approval record is not valid for the current objects"
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC11",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: extSub, Name: "AC11"}},
		Resources: []harness.ResourceSpec{{
			Name:       extResource,
			Containers: []string{harness.ContainerSAG},
			Database:   extDatabase,
			Agents:     []string{extSub},
		}},
		Fixture: "CREATE EXTENSION IF NOT EXISTS dblink",
		Run:     runExtensionApproval,
	})
}

func runExtensionApproval(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	sag := env.ContainerName(harness.ContainerSAG)

	t.Run("refused before approval", func(t *testing.T) {
		res := testExtensionResource(ctx, t, env)
		if res.ExitCode == 0 {
			t.Fatalf("sag resource test %s exited 0 with dblink and no approval; output %q", extResource, res.Stdout+res.Stderr)
		}
		if !strings.Contains(res.Stdout+res.Stderr, approveHintText) {
			t.Fatalf("sag resource test %s output %q; want the hint %q", extResource, res.Stdout+res.Stderr, approveHintText)
		}
	})

	t.Run("approve on a terminal", func(t *testing.T) {
		tty, err := env.ExecTTY(ctx, harness.ContainerSAG, "sag", "extension", "approve", extResource)
		if err != nil {
			t.Fatalf("podman exec -it: %v", err)
		}
		if err := tty.Expect(ctx, "type the resource name "+extResource+" to approve"); err != nil {
			t.Fatal(err)
		}
		if err := tty.Send(extResource + "\r"); err != nil {
			t.Fatalf("send confirmation: %v", err)
		}
		res, err := tty.Wait(ctx)
		if err != nil {
			t.Fatalf("wait: %v", err)
		}
		if res.ExitCode != 0 {
			t.Fatalf("sag extension approve %s exited %d; output %q", extResource, res.ExitCode, res.Stdout)
		}
		if !strings.Contains(res.Stdout, "dblink") || !strings.Contains(res.Stdout, "approval written") {
			t.Fatalf("sag extension approve %s output %q; want dblink and the write message", extResource, res.Stdout)
		}
	})

	t.Run("served after approval", func(t *testing.T) {
		if res := testExtensionResource(ctx, t, env); res.ExitCode != 0 {
			t.Fatalf("sag resource test %s after approval exited %d; output %q", extResource, res.ExitCode, res.Stdout+res.Stderr)
		}
		deadline := time.Now().Add(extServeWindow)
		for {
			names := listExtensionResources(ctx, t, env)
			if slices.Contains(names, extResource) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("list_resources = %v after %v; want %s", names, extServeWindow, extResource)
			}
			time.Sleep(2 * time.Second)
		}
	})

	t.Run("changed mac refused", func(t *testing.T) {
		original, err := harness.ReadContainerFile(ctx, sag, approvalRecordPath)
		if err != nil {
			t.Fatalf("read approval record: %v", err)
		}
		tampered, err := tamperMACByte(original)
		if err != nil {
			t.Fatal(err)
		}
		if err := harness.WriteContainerFile(ctx, sag, approvalRecordPath, tampered, 0o600); err != nil {
			t.Fatalf("write tampered record on the read-only container: %v", err)
		}
		res := testExtensionResource(ctx, t, env)
		if err := harness.WriteContainerFile(ctx, sag, approvalRecordPath, original, 0o600); err != nil {
			t.Fatalf("restore approval record: %v", err)
		}
		if res.ExitCode == 0 {
			t.Fatalf("sag resource test %s accepted a record with a changed mac; output %q", extResource, res.Stdout+res.Stderr)
		}
		if !strings.Contains(res.Stdout, invalidApprovalMsg) {
			t.Fatalf("sag resource test %s output %q after a changed mac; want %q", extResource, res.Stdout+res.Stderr, invalidApprovalMsg)
		}
		if res := testExtensionResource(ctx, t, env); res.ExitCode != 0 {
			t.Fatalf("sag resource test %s after restore exited %d; output %q", extResource, res.ExitCode, res.Stdout+res.Stderr)
		}
		deadline := time.Now().Add(extServeWindow)
		for queryExtensionCode(ctx, t, env) == "resource_unavailable" {
			if time.Now().After(deadline) {
				t.Fatalf("sql_query on %s returned resource_unavailable %v after the record restore", extResource, extServeWindow)
			}
			time.Sleep(2 * time.Second)
		}
	})

	t.Run("new risky extension removes the resource", func(t *testing.T) {
		conn, err := harness.ConnectDB(ctx, env.Postgres(env.Major()), extDatabase)
		if err != nil {
			t.Fatalf("connect %s: %v", extDatabase, err)
		}
		_, err = conn.PgConn().ExecParams(ctx, "CREATE EXTENSION IF NOT EXISTS file_fdw", nil, nil, nil, nil).Close()
		conn.Close(ctx)
		if err != nil {
			t.Fatalf("CREATE EXTENSION file_fdw: %v", err)
		}
		t.Cleanup(func() {
			cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			conn, err := harness.ConnectDB(cctx, env.Postgres(env.Major()), extDatabase)
			if err != nil {
				t.Errorf("connect %s: %v", extDatabase, err)
				return
			}
			defer conn.Close(cctx)
			if _, err := conn.PgConn().ExecParams(cctx, "DROP EXTENSION file_fdw", nil, nil, nil, nil).Close(); err != nil {
				t.Errorf("DROP EXTENSION file_fdw: %v", err)
			}
		})
		deadline := time.Now().Add(extRecheckWindow)
		for {
			code := queryExtensionCode(ctx, t, env)
			if code == "resource_unavailable" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("sql_query on %s returned %q %v after CREATE EXTENSION file_fdw; want resource_unavailable", extResource, code, extRecheckWindow)
			}
			time.Sleep(time.Second)
		}
		res := testExtensionResource(ctx, t, env)
		if res.ExitCode == 0 || !strings.Contains(res.Stdout+res.Stderr, "file_fdw") {
			t.Fatalf("sag resource test %s after file_fdw exited %d; output %q; want a refusal that names file_fdw", extResource, res.ExitCode, res.Stdout+res.Stderr)
		}
	})
}

type extensionTestResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

func testExtensionResource(ctx context.Context, t *testing.T, env harness.Env) extensionTestResult {
	t.Helper()
	res, err := env.Exec(ctx, harness.ContainerSAG, "sag", "resource", "test", extResource)
	if err != nil {
		t.Fatalf("podman exec sag resource test %s: %v", extResource, err)
	}
	return extensionTestResult{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr}
}

func tamperMACByte(record []byte) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(record, &m); err != nil {
		return nil, err
	}
	var mac string
	if err := json.Unmarshal(m["mac"], &mac); err != nil {
		return nil, err
	}
	b := []byte(mac)
	if b[0] == '0' {
		b[0] = '1'
	} else {
		b[0] = '0'
	}
	raw, err := json.Marshal(string(b))
	if err != nil {
		return nil, err
	}
	m["mac"] = raw
	return json.Marshal(m)
}

func listExtensionResources(ctx context.Context, t *testing.T, env harness.Env) []string {
	t.Helper()
	session, err := env.Client(ctx, harness.ContainerSAG, extSub)
	if err != nil {
		t.Fatalf("MCP client: %v", err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_resources"})
	if err != nil {
		t.Fatalf("list_resources: %v", err)
	}
	if res.IsError {
		t.Fatalf("list_resources returned an error result: %+v", res.Content)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Resources []struct {
			Name string `json:"name"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("list_resources content %s: %v", raw, err)
	}
	var names []string
	for _, r := range out.Resources {
		names = append(names, r.Name)
	}
	return names
}

func queryExtensionCode(ctx context.Context, t *testing.T, env harness.Env) string {
	t.Helper()
	session, err := env.Client(ctx, harness.ContainerSAG, extSub)
	if err != nil {
		t.Fatalf("MCP client: %v", err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "sql_query",
		Arguments: map[string]any{"resource": extResource, "sql": "SELECT 1"},
	})
	if err != nil {
		t.Fatalf("sql_query: %v", err)
	}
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
