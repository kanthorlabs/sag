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
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	groupTests["SGAC09_GroupedResources"] = func(t *testing.T, ctx context.Context) {
		SGAC09_GroupedResources(t, ctx)
	}
}

func SGAC09_GroupedResources(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	r := dxh.NewRunner()
	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)
	caPath := filepath.Join(cfgDir, "ca.pem")

	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatalf("SGAC09: read ca.pem: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("SGAC09: ca.pem: no certificate found")
	}

	sagBin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("SGAC09: test binary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()
	tty, err := dxh.StartTTY(ctx, groupDir, binDir, sagBin, "jwt", "generate", "pi")
	if err != nil {
		t.Fatalf("SGAC09: start jwt tty: %v", err)
	}
	if err := tty.Expect(ctx, "\n"); err != nil {
		t.Fatal("SGAC09: jwt generate did not print a line")
	}
	raw := tty.RawOutput()
	jwtRe := regexp.MustCompile(`eyJ[A-Za-z0-9+/=_-]+\.[A-Za-z0-9+/=_-]+\.[A-Za-z0-9+/=_-]+`)
	jwt := jwtRe.FindString(raw)
	if jwt != "" {
		tty.Redact(jwt)
	}
	if jwtCode, waitErr := tty.Wait(ctx); waitErr != nil || jwtCode != 0 {
		t.Fatalf("SGAC09: jwt generate: code=%d err=%v", jwtCode, waitErr)
	}
	if jwt == "" {
		t.Fatal("SGAC09: jwt generate: no JWT found in output")
	}

	mcpClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
		Timeout: 30 * time.Second,
	}

	for _, resource := range []string{"sgac08-orders", "sgac08-users"} {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sql_query","arguments":{"resource":%q,"sql":"SELECT 1 AS n"}}}`, resource)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, dxh.SuiteNames().MCPURL(), strings.NewReader(body))
		if err != nil {
			t.Fatalf("SGAC09: build MCP request for %s: %v", resource, err)
		}
		req.Header.Set("Authorization", "Bearer "+jwt)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")

		resp, err := mcpClient.Do(req)
		if err != nil {
			t.Fatalf("SGAC09: MCP call for %s: %v", resource, err)
		}
		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("SGAC09: read MCP response for %s: %v", resource, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("SGAC09: MCP HTTP %d for %s; body: %s", resp.StatusCode, resource, respBody)
		}

		bodyStr := string(respBody)
		mcpJSON := bodyStr
		for _, line := range strings.Split(bodyStr, "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.HasPrefix(line, "data: ") {
				mcpJSON = strings.TrimPrefix(line, "data: ")
				break
			}
		}
		var rpcResp struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				StructuredContent struct {
					Rows [][]any `json:"rows"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(mcpJSON)), &rpcResp); err != nil {
			t.Fatalf("SGAC09: parse MCP response for %s: %v", resource, err)
		}
		if rpcResp.Result.IsError {
			t.Fatalf("SGAC09: MCP tool error for %s: %s", resource, rpcResp.Result.Content[0].Text)
		}
		rows := rpcResp.Result.StructuredContent.Rows
		if len(rows) != 1 || len(rows[0]) != 1 || fmt.Sprint(rows[0][0]) != "1" {
			t.Errorf("SGAC09: SELECT 1 for %s: want [[1]]", resource)
		}
	}

	const item = "sag-test-sg-personal"
	inspectOut, err := r.Output(ctx, "podman", "container", "inspect", dxh.SuiteNames().Container())
	if err != nil {
		t.Fatalf("SGAC09: container inspect: %v", err)
	}
	var containers []struct {
		Secrets []struct {
			Name string `json:"Name"`
		} `json:"Secrets"`
		Config struct {
			Secrets []struct {
				Name string `json:"Name"`
			} `json:"Secrets"`
		} `json:"Config"`
	}
	if err := json.Unmarshal(inspectOut, &containers); err != nil {
		t.Fatalf("SGAC09: container inspect JSON: %v; received %d bytes", err, len(inspectOut))
	}
	count := 0
	if len(containers) > 0 {
		secrets := containers[0].Secrets
		if len(secrets) == 0 {
			secrets = containers[0].Config.Secrets
		}
		for _, s := range secrets {
			if s.Name == item {
				count++
			}
		}
	}
	if count != 1 {
		t.Errorf("SGAC09: item %s appears %d times in container mounts; want 1", item, count)
	}
}
