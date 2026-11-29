//go:build devxe2e

package devx_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	awsTests["SGAC24_AWSGroupContainerE2E"] = func(t *testing.T, ctx context.Context) {
		SGAC24_AWSGroupContainerE2E(t, ctx)
	}
}

func SGAC24_AWSGroupContainerE2E(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureLocalStack(t)

	r := dxh.NewRunner()
	uid := fmt.Sprintf("%d", os.Getuid())
	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)
	sagYAMLPath := filepath.Join(cfgDir, "sag.yaml")
	caPath := filepath.Join(cfgDir, "ca.pem")

	const group = "sg-ac24-team"
	const item = "sag-test-sg-ac24-team"
	const pgName = "sag-test-sg-ac24-pg"
	const resOrders = "sag-test-sg-ac24-orders"
	const resUsers = "sag-test-sg-ac24-users"

	pgDSN, pgErr := dxh.StartAWSTestPostgres(ctx, r, pgName)
	if pgErr != nil {
		t.Fatalf("SGAC24: start postgres: %v", pgErr)
	}
	t.Cleanup(func() {
		_, _ = r.Output(context.Background(), "podman", "stop", pgName)
	})

	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, res := range []string{resOrders, resUsers} {
			if resourceInSAGYAML(t, sagYAMLPath, res) {
				deleteViaStartTTY(t, cleanCtx, res)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		if exists, _ := dxh.LocalStackSecretExists(cleanCtx, item); exists {
			_ = dxh.LocalStackDeleteSecret(cleanCtx, item)
		}
		removeStorageGroup(t, sagYAMLPath, group)
	})

	addStorageGroup(t, sagYAMLPath, group, storageGroup{backend: "aws-sm", item: item, writable: true})
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC24: wait idle after group add: %v", err)
	}

	for _, res := range []string{resOrders, resUsers} {
		code, out := runSAG(t, ctx, []byte(pgDSN),
			"credential", "create", res,
			"--kind", "postgres",
			"--agent", "pi",
			"--group", group,
			"--tls", "disable",
			"--stdin",
		)
		if code != 0 {
			t.Fatalf("SGAC24: credential create %s exit %d; output: %s", res, code, out)
		}
		if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
			t.Fatalf("SGAC24: wait idle after create %s: %v", res, err)
		}
	}

	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatalf("SGAC24: read ca.pem: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("SGAC24: ca.pem: no certificate found")
	}

	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("SGAC24: test binary: %v", err)
	}
	gd := t.TempDir()
	bd := t.TempDir()
	tty, err := dxh.StartTTY(ctx, gd, bd, bin, "jwt", "generate", "pi")
	if err != nil {
		t.Fatalf("SGAC24: start jwt tty: %v", err)
	}
	if err := tty.Expect(ctx, "\n"); err != nil {
		t.Fatal("SGAC24: jwt generate did not print a line")
	}
	jwt := jwtRe.FindString(tty.RawOutput())
	if jwt != "" {
		tty.Redact(jwt)
	}
	if code, waitErr := tty.Wait(ctx); waitErr != nil || code != 0 {
		t.Fatalf("SGAC24: jwt generate: code=%d err=%v", code, waitErr)
	}
	if jwt == "" {
		t.Fatal("SGAC24: jwt generate: no JWT found")
	}

	mcpClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
		Timeout: 30 * time.Second,
	}

	deadline := time.Now().Add(90 * time.Second)
	for _, resource := range []string{resOrders, resUsers} {
		awsWaitAndSelect1(t, ctx, mcpClient, jwt, resource, deadline)
	}
}

func awsWaitAndSelect1(t *testing.T, ctx context.Context, client *http.Client, jwt, resource string, deadline time.Time) {
	t.Helper()
	for {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sql_query","arguments":{"resource":%q,"sql":"SELECT 1 AS n"}}}`, resource)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://localhost:8443/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatalf("SGAC24: build request for %s: %v", resource, err)
		}
		req.Header.Set("Authorization", "Bearer "+jwt)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")

		resp, err := client.Do(req)
		if err != nil {
			if time.Now().After(deadline) {
				t.Fatalf("SGAC24: MCP call for %s timed out: %v", resource, err)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("SGAC24: %s: %v", resource, ctx.Err())
			case <-time.After(2 * time.Second):
			}
			continue
		}
		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("SGAC24: read response for %s: %v", resource, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("SGAC24: HTTP %d for %s", resp.StatusCode, resource)
		}

		mcpJSON := string(respBody)
		for _, line := range strings.Split(mcpJSON, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "data: ") {
				mcpJSON = strings.TrimPrefix(strings.TrimSpace(line), "data: ")
				break
			}
		}

		var rpcResp struct {
			Result struct {
				IsError           bool `json:"isError"`
				StructuredContent struct {
					Rows [][]any `json:"rows"`
				} `json:"structuredContent"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(mcpJSON)), &rpcResp); err != nil {
			if time.Now().After(deadline) {
				t.Fatalf("SGAC24: parse response for %s: %v", resource, err)
			}
			time.Sleep(2 * time.Second)
			continue
		}
		if rpcResp.Result.IsError {
			if time.Now().After(deadline) {
				text := ""
				if len(rpcResp.Result.Content) > 0 {
					text = rpcResp.Result.Content[0].Text
				}
				t.Fatalf("SGAC24: tool error for %s: %s", resource, text)
			}
			time.Sleep(2 * time.Second)
			continue
		}
		rows := rpcResp.Result.StructuredContent.Rows
		if len(rows) != 1 || len(rows[0]) != 1 || fmt.Sprint(rows[0][0]) != "1" {
			t.Errorf("SGAC24: SELECT 1 for %s: want [[1]], got %v", resource, rows)
		}
		return
	}
}
