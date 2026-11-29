package awssso

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func fakeOIDCServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		resp := map[string]any{
			"accessToken":  "new-access-tok",
			"expiresIn":    3600,
			"tokenType":    "Bearer",
			"refreshToken": "new-refresh-tok",
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func fakeSSoServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"roleCredentials": map[string]any{
				"accessKeyId":     "AKId",
				"secretAccessKey": "secret",
				"sessionToken":    "sess",
				"expiration":      time.Now().Add(time.Hour).UnixMilli(),
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func TestDPAC28_InMemoryTokenRenewal(t *testing.T) {
	oidcSrv := fakeOIDCServer(t)
	defer oidcSrv.Close()

	ssoSrv := fakeSSoServer(t)
	defer ssoSrv.Close()

	sec := SSOSecret{
		AccessToken:           "expired-tok",
		ExpiresAt:             "2020-01-01T00:00:00Z",
		RefreshToken:          "refresh-tok",
		RegistrationExpiresAt: time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339),
		ClientId:              "client-id",
		ClientSecret:          "client-secret",
		Region:                "us-east-1",
		AccountId:             "123456789012",
		RoleName:              "ReadOnly",
	}
	endpts := SSOEndpointOptions{
		SSOBaseEndpoint:     ssoSrv.URL,
		SSOOIDCBaseEndpoint: oidcSrv.URL,
	}

	var scrubbed []string
	scrub := func(v string) { scrubbed = append(scrubbed, v) }

	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	if err := os.Chmod(homeDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(homeDir, 0o755) })

	p := NewProvider(sec, scrub, endpts)
	key, secretKey, tok, err := p.GetRoleCredentials(context.Background())
	if err != nil {
		t.Fatalf("GetRoleCredentials: %v", err)
	}
	if key != "AKId" {
		t.Errorf("accessKeyId = %q; want AKId", key)
	}
	if secretKey != "secret" {
		t.Errorf("secretAccessKey = %q; want secret", secretKey)
	}
	if tok != "sess" {
		t.Errorf("sessionToken = %q; want sess", tok)
	}

	entries, _ := os.ReadDir(homeDir)
	if len(entries) != 0 {
		t.Errorf("provider wrote files to home dir during in-memory renewal: %v", entries)
	}
}

func TestDPAC28_ExpiredNoRefreshToken(t *testing.T) {
	sec := SSOSecret{
		AccessToken: "expired-tok",
		ExpiresAt:   "2020-01-01T00:00:00Z",
		Region:      "us-east-1",
		AccountId:   "123456789012",
		RoleName:    "ReadOnly",
	}
	p := NewProvider(sec, func(string) {}, SSOEndpointOptions{})
	_, _, _, err := p.GetRoleCredentials(context.Background())
	if err != ErrSSOExpired {
		t.Fatalf("GetRoleCredentials error = %v; want ErrSSOExpired", err)
	}
}

func TestDPAC28_ValidTokenNoRenewalNeeded(t *testing.T) {
	callCount := 0
	oidcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		http.Error(w, "unexpected call", http.StatusInternalServerError)
	}))
	defer oidcSrv.Close()

	ssoSrv := fakeSSoServer(t)
	defer ssoSrv.Close()

	sec := SSOSecret{
		AccessToken: "valid-tok",
		ExpiresAt:   time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		Region:      "us-east-1",
		AccountId:   "123456789012",
		RoleName:    "ReadOnly",
	}
	endpts := SSOEndpointOptions{
		SSOBaseEndpoint:     ssoSrv.URL,
		SSOOIDCBaseEndpoint: oidcSrv.URL,
	}

	p := NewProvider(sec, func(string) {}, endpts)
	key, _, _, err := p.GetRoleCredentials(context.Background())
	if err != nil {
		t.Fatalf("GetRoleCredentials: %v", err)
	}
	if key != "AKId" {
		t.Errorf("accessKeyId = %q; want AKId", key)
	}
	if callCount != 0 {
		t.Errorf("OIDC server called %d times; want 0 (token was valid)", callCount)
	}
}
