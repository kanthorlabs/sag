//go:build devxe2e

package devx_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func findEnvVal(env []string, key string) string {
	prefix := key + "="
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			return strings.TrimPrefix(e, prefix)
		}
	}
	return ""
}

func setupFakeAgentHarness(t *testing.T, binDir string) (harnessDir string) {
	t.Helper()
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("DXAC39: git show-toplevel: %v", err)
	}
	pkg := filepath.Join(strings.TrimSpace(string(root)), "e2e", "devx", "cmd", "fakeharness")
	harnessDir = t.TempDir()
	bin := filepath.Join(harnessDir, "fakeharness")
	out, buildErr := exec.Command("go", "build", "-o", bin, pkg).CombinedOutput()
	if buildErr != nil {
		t.Fatalf("DXAC39: build fakeharness: %v\n%s", buildErr, out)
	}
	for _, name := range []string{"claude", "pi"} {
		link := filepath.Join(binDir, name)
		if err := os.Symlink(bin, link); err != nil {
			t.Fatalf("DXAC39: symlink %s: %v", name, err)
		}
	}
	return harnessDir
}

func listMCPResources(t *testing.T, ctx context.Context, sagCfgDir, jwtStr string) ([]string, error) {
	t.Helper()
	caPEM, err := os.ReadFile(filepath.Join(sagCfgDir, "ca.pem"))
	if err != nil {
		return nil, fmt.Errorf("read ca.pem: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("ca.pem: no certificate")
	}
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}},
		Timeout:   10 * time.Second,
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_resources","arguments":{}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dxh.SuiteNames().MCPURL(),
		strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+jwtStr)
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("POST /mcp: status %d", resp.StatusCode)
	}
	var result struct {
		Result struct {
			StructuredContent struct {
				Resources []struct {
					Name string `json:"name"`
				} `json:"resources"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	names := make([]string, 0, len(result.Result.StructuredContent.Resources))
	for _, r := range result.Result.StructuredContent.Resources {
		names = append(names, r.Name)
	}
	return names, nil
}

func waitForResource(t *testing.T, ctx context.Context, sagCfgDir, jwt, credName string) ([]string, bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var names []string
	for time.Now().Before(deadline) {
		var err error
		names, err = listMCPResources(t, ctx, sagCfgDir, jwt)
		if err == nil {
			for _, n := range names {
				if n == credName {
					return names, true
				}
			}
		}
		time.Sleep(1 * time.Second)
	}
	logCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	logCmd := exec.CommandContext(logCtx, "podman", "logs", dxh.SuiteNames().Container())
	out, _ := logCmd.CombinedOutput()
	sc := bufio.NewScanner(bytes.NewReader(out))
	matched := 0
	for sc.Scan() {
		line := sc.Text()
		lower := strings.ToLower(line)
		if strings.Contains(lower, "resource") || strings.Contains(lower, strings.ToLower(credName)) {
			t.Logf("sag log: %s", line)
			matched++
		}
	}
	if matched == 0 {
		t.Logf("sag log: no lines matched (total bytes: %d)", len(out))
	}
	return names, false
}
