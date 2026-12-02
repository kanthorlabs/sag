//go:build devxe2e

package devx_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
	"github.com/kanthorlabs/sag/internal/dep/ssm/ssmfake"
)

func init() {
	depsTests["DPAC29_ContainerSSME2E"] = func(t *testing.T, ctx context.Context) {
		DPAC29_ContainerSSME2E(t, ctx)
	}
}

func DPAC29_ContainerSSME2E(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	r := dxh.NewRunner()
	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)

	pgName := "sag-dp29-pg"
	pgDSN, err := dxh.StartAWSTestPostgres(ctx, r, pgName)
	if err != nil {
		t.Fatalf("DPAC29: start postgres: %v", err)
	}
	t.Cleanup(func() {
		ctx2 := context.WithoutCancel(ctx)
		if _, err := r.Output(ctx2, "podman", "rm", "--force", "--ignore", "--volumes", "--time", "0", pgName); err != nil {
			t.Logf("DPAC29: cleanup postgres: %v", err)
		}
	})

	pgPublish, err := dxh.PublishAddr(ctx, r)
	if err != nil {
		t.Fatalf("DPAC29: publish address: %v", err)
	}
	pgHostAddr := net.JoinHostPort(pgPublish, extractDSNPort(t, pgDSN))

	oidcLn := listenOnRandomPort(t)
	ssoLn := listenOnRandomPort(t)
	ssmAPILn := listenOnRandomPort(t)
	proxyLn := listenOnRandomPort(t)

	var oidcCalls atomic.Int64
	oidcSrv := startFakeOIDCServer(t, oidcLn, &oidcCalls)
	ssoSrv := startFakeSSOServer(t, ssoLn)
	proxy, relay := startFakeSSMAgentProxy(t, proxyLn, pgHostAddr)
	proxyPort := portFromAddr(proxy.Listener.Addr())
	ssmAPISrv := startFakeSSMAPIServer(t, ssmAPILn, proxyPort)

	t.Cleanup(func() {
		oidcSrv.Close()
		ssoSrv.Close()
		ssmAPISrv.Close()
		proxy.Close()
	})

	oidcURL := "http://host.containers.internal:" + portFromAddr(oidcSrv.Listener.Addr())
	ssoURL := "http://host.containers.internal:" + portFromAddr(ssoSrv.Listener.Addr())
	ssmAPIURL := "http://host.containers.internal:" + portFromAddr(ssmAPISrv.Listener.Addr())

	t.Setenv("SAG_TEST_AWS_ENDPOINT_SSO_OIDC", oidcURL)
	t.Setenv("SAG_TEST_AWS_ENDPOINT_SSO", ssoURL)
	t.Setenv("SAG_TEST_AWS_ENDPOINT_SSM", ssmAPIURL)

	ssoJSON := buildSSOSecretJSON(t, oidcURL)
	if err := createPodmanSecret(ctx, r, dxh.SuiteNames().DepSecret("dp29-bastion"), ssoJSON); err != nil {
		t.Fatalf("DPAC29: create sso secret: %v", err)
	}
	t.Cleanup(func() {
		ctx2 := context.WithoutCancel(ctx)
		if _, err := r.Output(ctx2, "podman", "secret", "rm", dxh.SuiteNames().DepSecret("dp29-bastion")); err != nil {
			t.Logf("DPAC29: cleanup sso secret: %v", err)
		}
	})

	sagYAML := filepath.Join(cfgDir, "sag.yaml")
	origYAML, err := os.ReadFile(sagYAML)
	if err != nil {
		t.Fatalf("DPAC29: read sag.yaml: %v", err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(sagYAML, origYAML, 0o644); err != nil {
			t.Logf("DPAC29: restore sag.yaml: %v", err)
		}
	})

	if err := addDependencyToSAGYAML(sagYAML); err != nil {
		t.Fatalf("DPAC29: patch sag.yaml: %v", err)
	}

	out, err := runSAGOutput(t, ctx, "service", "stop")
	if err != nil {
		t.Fatalf("DPAC29: service stop: %v\n%s", err, out)
	}
	out, err = runSAGOutput(t, ctx, "service", "start")
	if err != nil {
		t.Fatalf("DPAC29: service start: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		ctx2 := context.WithoutCancel(ctx)
		if err := os.WriteFile(sagYAML, origYAML, 0o644); err != nil {
			t.Logf("DPAC29: restore sag.yaml before restart: %v", err)
		}
		if _, err := runSAGOutput(t, ctx2, "service", "stop"); err != nil {
			t.Logf("DPAC29: cleanup service stop: %v", err)
		}
		if _, err := runSAGOutput(t, ctx2, "service", "start"); err != nil {
			t.Logf("DPAC29: cleanup service start: %v", err)
		}
	})

	caPath := filepath.Join(cfgDir, "ca.pem")
	if err := healthzOK(ctx, caPath); err != nil {
		t.Fatalf("DPAC29: healthz after service start: %v", err)
	}

	vpcDSN := vpcDSN(pgDSN)
	createCtx, createCancel := context.WithTimeout(ctx, 3*time.Minute)
	defer createCancel()
	code, credOut := runSAG(t, createCtx, []byte(vpcDSN),
		"credential", "create", "dp29-db",
		"--kind", "postgres",
		"--agent", "claude-code-dev",
		"--via", "dp29-bastion",
		"--tls", "disable",
		"--stdin",
	)
	if code != 0 {
		t.Fatalf("DPAC29: credential create dp29-db: exit %d; output: %s", code, credOut)
	}
	if relay.sessions.Load() < 1 {
		t.Fatal("DPAC29: credential check did not reach PostgreSQL through the SSM tunnel")
	}
	t.Cleanup(func() {
		ctx2 := context.WithoutCancel(ctx)
		if _, err := r.Output(ctx2, "podman", "secret", "rm", dxh.SuiteNames().ResConnSecret("dp29-db")); err != nil {
			t.Logf("DPAC29: cleanup conn secret: %v", err)
		}
	})
	if err := healthzOK(ctx, caPath); err != nil {
		t.Fatalf("DPAC29: healthz after credential create: %v", err)
	}

	groupDir := t.TempDir()
	binDir := t.TempDir()
	sagBin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("DPAC29: test binary: %v", err)
	}

	tty, err := dxh.StartTTY(ctx, groupDir, binDir, sagBin, "jwt", "generate", "claude-code-dev")
	if err != nil {
		t.Fatalf("DPAC29: start tty for jwt: %v", err)
	}
	if err := tty.Expect(ctx, "\n"); err != nil {
		t.Fatal("DPAC29: jwt generate did not print a line")
	}
	raw := tty.RawOutput()
	jwtRe29 := regexp.MustCompile(`eyJ[A-Za-z0-9+/=_-]+\.[A-Za-z0-9+/=_-]+\.[A-Za-z0-9+/=_-]+`)
	jwt := jwtRe29.FindString(raw)
	if jwt != "" {
		tty.Redact(jwt)
	}
	jwtCode, waitErr := tty.Wait(ctx)
	if waitErr != nil {
		t.Fatalf("DPAC29: jwt generate wait: %v", waitErr)
	}
	if jwtCode != 0 {
		t.Fatalf("DPAC29: jwt generate exit %d; want 0", jwtCode)
	}
	if jwt == "" {
		t.Fatal("DPAC29: jwt generate: no JWT found in terminal output")
	}

	caPEM, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatalf("DPAC29: read ca.pem: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("DPAC29: ca.pem: no certificate found")
	}
	mcpClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
		Timeout: 30 * time.Second,
	}

	mcpBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sql_query","arguments":{"resource":"dp29-db","sql":"SELECT 1 AS n"}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dxh.SuiteNames().MCPURL(),
		strings.NewReader(mcpBody))
	if err != nil {
		t.Fatalf("DPAC29: build MCP request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2025-06-18")

	resp, err := mcpClient.Do(req)
	if err != nil {
		t.Fatalf("DPAC29: sql_query MCP call: %v", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("DPAC29: read sql_query response: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DPAC29: sql_query HTTP %d; want 200; body: %s", resp.StatusCode, respBody)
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
		t.Fatalf("DPAC29: parse sql_query response: %v; body: %s", err, respBody)
	}
	if len(rpcResp.Result.Content) == 0 {
		t.Fatalf("DPAC29: sql_query response has no content; body: %s", respBody)
	}
	if rpcResp.Result.IsError {
		t.Fatalf("DPAC29: sql_query returned a tool error: %s", rpcResp.Result.Content[0].Text)
	}
	rows := rpcResp.Result.StructuredContent.Rows
	if len(rows) != 1 || len(rows[0]) != 1 || fmt.Sprint(rows[0][0]) != "1" {
		t.Fatalf("DPAC29: sql_query rows = %v; want [[1]]", rows)
	}
	if relay.sessions.Load() < 2 {
		t.Fatal("DPAC29: the serve container did not reach PostgreSQL through its own SSM tunnel session")
	}

	t.Run("CLAC15_DaemonReloadDepReady", func(t *testing.T) {
		reloadCmd := exec.CommandContext(ctx, "podman", "exec", "-i", dxh.SuiteNames().Container(), "sag", "dep", "reload", "dp29-bastion")
		reloadCmd.Stdin = bytes.NewReader(ssoJSON)
		reloadOut, err := reloadCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("CLAC15: dep reload: %v\n%s", err, reloadOut)
		}

		select1Body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sql_query","arguments":{"resource":"dp29-db","sql":"SELECT 1 AS n"}}}`
		req2, err := http.NewRequestWithContext(ctx, http.MethodPost, dxh.SuiteNames().MCPURL(),
			strings.NewReader(select1Body))
		if err != nil {
			t.Fatalf("CLAC15: build MCP request: %v", err)
		}
		req2.Header.Set("Authorization", "Bearer "+jwt)
		req2.Header.Set("Content-Type", "application/json")
		req2.Header.Set("Accept", "application/json, text/event-stream")
		req2.Header.Set("Mcp-Protocol-Version", "2025-06-18")

		resp2, err := mcpClient.Do(req2)
		if err != nil {
			t.Fatalf("CLAC15: sql_query MCP call: %v", err)
		}
		defer resp2.Body.Close()
		body2, err := io.ReadAll(resp2.Body)
		if err != nil {
			t.Fatalf("CLAC15: read sql_query response: %v", err)
		}
		if resp2.StatusCode != http.StatusOK {
			t.Fatalf("CLAC15: sql_query HTTP %d; want 200; body: %s", resp2.StatusCode, body2)
		}

		mcpJSON2 := string(body2)
		for _, line := range strings.Split(string(body2), "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.HasPrefix(line, "data: ") {
				mcpJSON2 = strings.TrimPrefix(line, "data: ")
				break
			}
		}
		var rpc2 struct {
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
		if err := json.Unmarshal([]byte(strings.TrimSpace(mcpJSON2)), &rpc2); err != nil {
			t.Fatalf("CLAC15: parse sql_query response: %v; body: %s", err, body2)
		}
		if len(rpc2.Result.Content) == 0 {
			t.Fatalf("CLAC15: sql_query response has no content; body: %s", body2)
		}
		if rpc2.Result.IsError {
			t.Fatalf("CLAC15: sql_query returned a tool error: %s", rpc2.Result.Content[0].Text)
		}
		rows2 := rpc2.Result.StructuredContent.Rows
		if len(rows2) != 1 || len(rows2[0]) != 1 || fmt.Sprint(rows2[0][0]) != "1" {
			t.Fatalf("CLAC15: sql_query rows = %v; want [[1]]", rows2)
		}
	})

	t.Run("LCAC10_DependencyStatusVisibility", func(t *testing.T) {
		runDependencyStatusVisibility(t, ctx, mcpClient, jwt)
	})

	t.Run("LCAC11_DependencyRefreshErrors", func(t *testing.T) {
		runDependencyRefreshErrors(t, ctx, mcpClient, jwt)
	})

	t.Run("LCAC15_RestartUsesStoredToken", func(t *testing.T) {
		runRestartUsesStoredToken(t, ctx, mcpClient, jwt, caPath, &oidcCalls)
	})
}

func listenOnRandomPort(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("DPAC29: listen 0.0.0.0:0: %v", err)
	}
	return ln
}

func portFromAddr(addr net.Addr) string {
	_, port, _ := net.SplitHostPort(addr.String())
	return port
}

func startFakeOIDCServer(t *testing.T, ln net.Listener, calls *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		resp := map[string]any{
			"accessToken":  "dp29-new-access-token",
			"expiresIn":    28800,
			"tokenType":    "Bearer",
			"refreshToken": "dp29-new-refresh-token",
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	srv.Listener = ln
	srv.Start()
	return srv
}

func startFakeSSOServer(t *testing.T, ln net.Listener) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"roleCredentials": map[string]any{
				"accessKeyId":     "AKIADP29FAKE",
				"secretAccessKey": "dp29-secret-fake",
				"sessionToken":    "dp29-session-fake",
				"expiration":      time.Now().Add(time.Hour).UnixMilli(),
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	srv.Listener = ln
	srv.Start()
	return srv
}

type fakeSSMProxy struct {
	pgAddr   string
	sessions atomic.Int64
}

type fakeSSMSession struct {
	agent  *ssmfake.Agent
	pgAddr string
	relay  *atomic.Int64

	mu     sync.Mutex
	pgConn net.Conn
	seqOut int64
}

func startFakeSSMAgentProxy(t *testing.T, ln net.Listener, pgAddr string) (*httptest.Server, *fakeSSMProxy) {
	t.Helper()
	p := &fakeSSMProxy{pgAddr: pgAddr}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := &fakeSSMSession{pgAddr: p.pgAddr, relay: &p.sessions, seqOut: ssmfake.FirstDataSequenceNumber}
		s.agent = ssmfake.NewAgent(ssmfake.AgentConfig{OnData: s.onData})
		s.agent.ServeHTTP(w, r)
		s.mu.Lock()
		if s.pgConn != nil {
			_ = s.pgConn.Close()
		}
		s.mu.Unlock()
	}))
	srv.Listener = ln
	srv.Start()
	return srv, p
}

func (s *fakeSSMSession) onData(payload []byte) []byte {
	s.mu.Lock()
	if s.pgConn == nil {
		conn, err := net.DialTimeout("tcp", s.pgAddr, 5*time.Second)
		if err != nil {
			s.mu.Unlock()
			_ = s.agent.SendFlag(context.Background(), ssmfake.FlagConnectToPortError)
			return nil
		}
		s.pgConn = conn
		s.relay.Add(1)
		go s.readLoop(conn)
	}
	pgConn := s.pgConn
	s.mu.Unlock()
	_, _ = pgConn.Write(payload)
	return nil
}

func (s *fakeSSMSession) readLoop(conn net.Conn) {
	buf := make([]byte, 32*1024)
	ctx := context.Background()
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			payload := make([]byte, n)
			copy(payload, buf[:n])
			s.mu.Lock()
			seq := s.seqOut
			s.seqOut++
			s.mu.Unlock()
			var id [16]byte
			id[0] = byte(seq & 0xff)
			id[1] = byte((seq >> 8) & 0xff)
			_ = s.agent.SendOutputWithID(ctx, seq, 0, id, payload)
		}
		if err != nil {
			_ = s.agent.SendFlag(ctx, ssmfake.FlagTerminateSession)
			return
		}
	}
}

func startFakeSSMAPIServer(t *testing.T, ln net.Listener, proxyPort string) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamURL := "ws://host.containers.internal:" + proxyPort + "/stream"
		resp := map[string]any{
			"SessionId":  "dp29-session",
			"StreamUrl":  streamURL,
			"TokenValue": "dp29-token",
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	srv.Listener = ln
	srv.Start()
	return srv
}

func buildSSOSecretJSON(t *testing.T, oidcURL string) []byte {
	t.Helper()
	past := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	farFuture := time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339)
	sec := map[string]any{
		"accessToken":           "dp29-expired-access-token",
		"expiresAt":             past,
		"refreshToken":          "dp29-refresh-token",
		"clientId":              "dp29-client-id",
		"clientSecret":          "dp29-client-secret",
		"registrationExpiresAt": farFuture,
		"region":                "us-east-1",
		"startUrl":              oidcURL,
		"accountId":             "123456789012",
		"roleName":              "dp29-role",
	}
	data, err := json.Marshal(sec)
	if err != nil {
		t.Fatalf("DPAC29: marshal sso secret: %v", err)
	}
	return data
}

func createPodmanSecret(ctx context.Context, r dxh.Runner, name string, data []byte) error {
	out, err := r.Output(ctx, "podman", "secret", "ls", "--filter", "name=^"+name+"$", "--format", "{{.Name}}")
	if err != nil {
		return fmt.Errorf("list secret: %w", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		if _, err := r.Output(ctx, "podman", "secret", "rm", name); err != nil {
			return fmt.Errorf("rm existing secret %s: %w", name, err)
		}
	}
	cmd := exec.CommandContext(ctx, "podman", "secret", "create", name, "-")
	cmd.Stdin = bytes.NewReader(data)
	out2, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("create secret %s: %w\n%s", name, err, out2)
	}
	return nil
}

func extractDSNPort(t *testing.T, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || u.Port() == "" {
		t.Fatalf("DPAC29: cannot extract port from the test DSN")
	}
	return u.Port()
}

func addDependencyToSAGYAML(sagYAML string) error {
	data, err := os.ReadFile(sagYAML)
	if err != nil {
		return err
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("unexpected YAML structure")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("root is not a mapping")
	}

	upsertYAMLMapping(root, "dependencies", newSSMDepYAMLNode())

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return err
	}
	tmp := sagYAML + ".dp29.new"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, sagYAML)
}

func upsertYAMLMapping(root *yaml.Node, key string, newNode *yaml.Node) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			existing := root.Content[i+1]
			existing.Content = append(existing.Content, newNode.Content...)
			return
		}
	}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		newNode,
	)
}

func newSSMDepYAMLNode() *yaml.Node {
	return &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "dp29-bastion"},
			{
				Kind: yaml.MappingNode,
				Tag:  "!!map",
				Content: []*yaml.Node{
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "kind"},
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "aws-ssm"},
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "target"},
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "i-dp29fake000000001"},
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "region"},
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "us-east-1"},
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "profile"},
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "dp29-bastion"},
				},
			},
		},
	}
}

func vpcDSN(pgDSN string) string {
	u, err := url.Parse(pgDSN)
	if err != nil {
		return pgDSN
	}
	_, port, _ := net.SplitHostPort(u.Host)
	if port != "" {
		u.Host = net.JoinHostPort("dp29-db.vpc-only.invalid", port)
	} else {
		u.Host = "dp29-db.vpc-only.invalid"
	}
	return u.String()
}
