//go:build e2e

package e2e

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/oklog/ulid/v2"

	"github.com/kanthorlabs/sag/e2e/harness"
	"github.com/kanthorlabs/sag/internal/keys"
	"github.com/kanthorlabs/sag/internal/token"
)

const jwtTestSub = "ac03"

const mcpInitRequest = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"ac03","version":"1"}}}`

func init() {
	harness.Register(harness.AC{
		ID:     "AC03",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: jwtTestSub, Name: "AC03"}},
		Resources: []harness.ResourceSpec{{
			Name:       "ac03",
			Containers: []string{harness.ContainerSAG, harness.ContainerV2},
			Agents:     []string{jwtTestSub},
		}},
		Run: runJWTRejects,
	})
}

func jwtClaims(now time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"sub":  jwtTestSub,
		"name": "AC03",
		"kind": token.Kind,
		"iat":  now.Add(-time.Hour).Unix(),
		"exp":  now.Add(time.Hour).Unix(),
		"jti":  ulid.Make().String(),
	}
}

func withClaim(c jwt.MapClaims, name string, value any) jwt.MapClaims {
	out := jwt.MapClaims{}
	for k, v := range c {
		out[k] = v
	}
	if value == nil {
		delete(out, name)
	} else {
		out[name] = value
	}
	return out
}

func signJWT(t *testing.T, method jwt.SigningMethod, key []byte, c jwt.MapClaims) string {
	t.Helper()
	raw, err := jwt.NewWithClaims(method, c).SignedString(key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return raw
}

func signNoneAlg(t *testing.T, c jwt.MapClaims) string {
	t.Helper()
	payload, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + enc.EncodeToString(payload) + "."
}

func jwtIssuerKey(t *testing.T, env harness.Env, version int) []byte {
	t.Helper()
	key, err := keys.JWTKey(env.MasterKey(), version)
	if err != nil {
		t.Fatalf("derive JWT key v%d: %v", version, err)
	}
	return key
}

func mcpEndpointURL(env harness.Env, container string) string {
	u := strings.TrimSuffix(env.URL(container), "/")
	if strings.HasSuffix(u, "/mcp") {
		return u
	}
	return u + "/mcp"
}

func postMCP(ctx context.Context, t *testing.T, env harness.Env, container, raw string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mcpEndpointURL(env, container), strings.NewReader(mcpInitRequest))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+raw)
	resp, err := env.HTTPClient().Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", container, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func expectJWTAccepted(ctx context.Context, t *testing.T, env harness.Env, container, raw string) {
	t.Helper()
	resp := postMCP(ctx, t, env, container, raw)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: valid JWT got HTTP %d; want 200", container, resp.StatusCode)
	}
}

func expectJWTRejected(ctx context.Context, t *testing.T, env harness.Env, container, raw string, cause token.Cause) {
	t.Helper()
	resp := postMCP(ctx, t, env, container, raw)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("%s: HTTP %d; want 401", container, resp.StatusCode)
	}
	challenge := resp.Header.Get("WWW-Authenticate")
	if got := resp.Header.Values("WWW-Authenticate"); len(got) != 1 || got[0] != "Bearer" {
		t.Fatalf("%s: WWW-Authenticate = %q; want exactly [Bearer]", container, got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if len(body) != 0 {
		t.Fatalf("%s: 401 body has %d bytes; want empty", container, len(body))
	}
	if cause != token.CauseUnauthenticated && strings.Contains(string(body)+challenge, string(cause)) {
		t.Fatalf("%s: response reveals the cause %q", container, cause)
	}
}

func runJWTRejects(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	now := time.Now()
	v1 := jwtIssuerKey(t, env, 1)
	v2 := jwtIssuerKey(t, env, 2)
	otherKey := make([]byte, 32)
	if _, err := rand.Read(otherKey); err != nil {
		t.Fatalf("random key: %v", err)
	}

	t.Run("controls", func(t *testing.T) {
		expectJWTAccepted(ctx, t, env, harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS256, v1, jwtClaims(now)))
		expectJWTAccepted(ctx, t, env, harness.ContainerV2, signJWT(t, jwt.SigningMethodHS256, v2, jwtClaims(now)))

		issuedV1, err := env.Token(ctx, harness.ContainerSAG, jwtTestSub)
		if err != nil {
			t.Fatalf("jwt generate on %s: %v", harness.ContainerSAG, err)
		}
		expectJWTAccepted(ctx, t, env, harness.ContainerSAG, issuedV1)
		expectJWTRejected(ctx, t, env, harness.ContainerV2, issuedV1, token.CauseUnauthenticated)

		issuedV2, err := env.Token(ctx, harness.ContainerV2, jwtTestSub)
		if err != nil {
			t.Fatalf("jwt generate on %s: %v", harness.ContainerV2, err)
		}
		expectJWTAccepted(ctx, t, env, harness.ContainerV2, issuedV2)
		expectJWTRejected(ctx, t, env, harness.ContainerSAG, issuedV2, token.CauseUnauthenticated)
	})

	valid := jwtClaims(now)
	cases := []struct {
		name      string
		container string
		raw       string
		cause     token.Cause
	}{
		{"wrong signature", harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS256, otherKey, valid), token.CauseUnauthenticated},
		{"alg none", harness.ContainerSAG, signNoneAlg(t, valid), token.CauseUnauthenticated},
		{"alg HS512", harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS512, v1, valid), token.CauseUnauthenticated},
		{"unknown claim", harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS256, v1, withClaim(valid, "role", "admin")), token.CauseUnknownClaim},
		{"missing jti", harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS256, v1, withClaim(valid, "jti", nil)), token.CauseMissingClaim},
		{"kind other than agent", harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS256, v1, withClaim(valid, "kind", "human")), token.CauseInvalidType},
		{"expired", harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS256, v1, withClaim(withClaim(valid, "iat", now.Add(-2*time.Hour).Unix()), "exp", now.Add(-time.Hour).Unix())), token.CauseExpired},
		{"iat in the future", harness.ContainerSAG, signJWT(t, jwt.SigningMethodHS256, v1, withClaim(withClaim(valid, "iat", now.Add(time.Hour).Unix()), "exp", now.Add(2*time.Hour).Unix())), token.CauseNotYetIssued},
		{"auth.version 1 after change to 2", harness.ContainerV2, signJWT(t, jwt.SigningMethodHS256, v1, valid), token.CauseUnauthenticated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expectJWTRejected(ctx, t, env, tc.container, tc.raw, tc.cause)
		})
	}
}
