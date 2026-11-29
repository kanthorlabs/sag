//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	originSub          = "ac28"
	originContainer    = "sag-ac28"
	allowedOrigin      = "https://agent.example"
	blockedOrigin      = "https://evil.example"
	originInitRequest  = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"ac28","version":"1"}}}`
	originCause        = "origin"
	missingBearerCause = "missing_bearer"
)

var (
	originTestAgents    = []harness.AgentSpec{{Sub: originSub, Name: "AC28"}}
	originTestResources = []harness.ResourceSpec{{Name: "ac28", Agents: []string{originSub}}}
)

func init() {
	harness.Register(harness.AC{
		ID:        "AC28",
		Phase:     harness.PhaseParallel,
		Agents:    originTestAgents,
		Resources: originTestResources,
		Run:       runEndpointAuthOrigin,
	})
}

func runEndpointAuthOrigin(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	startOriginSAG(ctx, t, env)
	jwt, err := env.Token(ctx, originContainer, originSub)
	if err != nil {
		t.Fatalf("token: %v", err)
	}

	resp := postOriginMCP(ctx, t, env, "", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no JWT: HTTP %d; want 401", resp.StatusCode)
	}
	expectOriginForbidden(ctx, t, env, "", blockedOrigin)
	expectOriginForbidden(ctx, t, env, jwt, blockedOrigin)

	resp = postOriginMCP(ctx, t, env, "", allowedOrigin)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("allowed origin without JWT: HTTP %d; want 401", resp.StatusCode)
	}
	resp = postOriginMCP(ctx, t, env, jwt, allowedOrigin)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("allowed origin with JWT: HTTP %d; want 200", resp.StatusCode)
	}

	causes := readAuthCauses(ctx, t, env)
	want := []string{missingBearerCause, originCause, originCause, missingBearerCause}
	if strings.Join(causes, ",") != strings.Join(want, ",") {
		t.Fatalf("authentication failure causes = %q; want %q (one origin record per 403)", causes, want)
	}
}

func startOriginSAG(ctx context.Context, t *testing.T, env harness.Env) {
	t.Helper()
	config, err := harness.Compose([]harness.AC{{ID: "AC28", Agents: originTestAgents, Resources: originTestResources}}, harness.ContainerSAG)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	config = strings.Replace(config, "server:\n", "server:\n    allowed_origins: [\""+allowedOrigin+"\"]\n", 1)
	c, err := env.StartSAG(ctx, harness.ContainerSpec{Name: originContainer, Config: config})
	if err != nil {
		t.Fatalf("start %s: %v", originContainer, err)
	}
	t.Cleanup(func() { _ = c.Remove(context.Background()) })

	deadline := time.Now().Add(2 * time.Minute)
	for {
		probe, cancelProbe := context.WithTimeout(ctx, 5*time.Second)
		err := c.Healthz(probe)
		cancelProbe()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			logs, _ := c.Logs(ctx)
			t.Fatalf("%s not healthy: %v\nconfig:\n%s\nlogs:\n%s", originContainer, err, config, logs)
		}
		time.Sleep(time.Second)
	}
}

func postOriginMCP(ctx context.Context, t *testing.T, env harness.Env, jwt, origin string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, env.URL(originContainer)+"/mcp", strings.NewReader(originInitRequest))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := env.HTTPClient().Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func expectOriginForbidden(ctx context.Context, t *testing.T, env harness.Env, jwt, origin string) {
	t.Helper()
	resp := postOriginMCP(ctx, t, env, jwt, origin)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("Origin %s, JWT %v: HTTP %d; want 403", origin, jwt != "", resp.StatusCode)
	}
	if len(body) != 0 || resp.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("403 body %q, WWW-Authenticate %q; want both empty", body, resp.Header.Get("WWW-Authenticate"))
	}
}

func readAuthCauses(ctx context.Context, t *testing.T, env harness.Env) []string {
	t.Helper()
	records, err := env.Audit(ctx, originContainer)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	var causes []string
	for _, raw := range records {
		var rec map[string]any
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("audit line %s: %v", raw, err)
		}
		if rec["sub"] != nil {
			t.Fatalf("audit record with sub; want authentication failures only: %s", raw)
		}
		if rec["jti"] != nil || rec["decision"] != "deny" || rec["reason"] != "unauthenticated" {
			t.Fatalf("authentication failure record = %s", raw)
		}
		cause, _ := rec["auth_cause"].(string)
		causes = append(causes, cause)
	}
	return causes
}
