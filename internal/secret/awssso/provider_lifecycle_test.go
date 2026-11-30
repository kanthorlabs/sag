package awssso

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func fakeOIDCRenewServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		resp := map[string]any{
			"accessToken": "renewed-tok",
			"expiresIn":   3600,
			"tokenType":   "Bearer",
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func fakeOIDC500Server(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal error", http.StatusInternalServerError)
	}))
}

func fakeOIDCAuthErrServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"__type":  "InvalidGrantException",
			"message": "grant is invalid",
		})
	}))
}

func fakeSSOCredsServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		resp := map[string]any{
			"roleCredentials": map[string]any{
				"accessKeyId":     "TESTAKID",
				"secretAccessKey": "TESTSAK",
				"sessionToken":    "TESTSTOK",
				"expiration":      time.Now().Add(time.Hour).UnixMilli(),
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func baseSec(oidcURL, ssoURL string) SSOSecret {
	return SSOSecret{
		AccessToken:           "initial-tok",
		ExpiresAt:             time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		RefreshToken:          "refresh-tok",
		ClientId:              "client-id",
		ClientSecret:          "client-cred",
		RegistrationExpiresAt: time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339),
		Region:                "us-east-1",
		StartUrl:              "https://example.awsapps.com/start",
		AccountId:             "123456789012",
		RoleName:              "TestRole",
	}
}

func TestCreateTokenServerErrorNotExpired(t *testing.T) {
	srv500 := fakeOIDC500Server(t)
	defer srv500.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(srv500.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: srv500.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)

	_, _, err := p.accessToken(context.Background())
	if err == nil {
		t.Fatal("accessToken: want error, got nil")
	}
	if errors.Is(err, ErrSSOExpired) {
		t.Fatalf("accessToken: HTTP 500 must not return ErrSSOExpired; got %v", err)
	}
}

func TestCreateTokenAuthErrorIsExpired(t *testing.T) {
	srvAuth := fakeOIDCAuthErrServer(t)
	defer srvAuth.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(srvAuth.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: srvAuth.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)

	_, _, err := p.accessToken(context.Background())
	if !errors.Is(err, ErrSSOExpired) {
		t.Fatalf("accessToken: InvalidGrantException must return ErrSSOExpired; got %v", err)
	}
}

func TestRenewFalseTokenFresh11Min(t *testing.T) {
	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(oidcSrv.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(11 * time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)
	p.cachedKey = "existing-key"
	p.credExpiry = time.Now().Add(11 * time.Minute)

	renewed, err := p.Renew(context.Background(), false)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed {
		t.Fatal("Renew(false) with 11min token: tokenRenewed must be false")
	}
	if oidcCalls.Load() != 0 {
		t.Fatalf("Renew(false) with 11min token: CreateToken called %d times; want 0", oidcCalls.Load())
	}
}

func TestRenewFalseToken9Min(t *testing.T) {
	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(oidcSrv.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(9 * time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)
	p.cachedKey = "existing-key"
	p.credExpiry = time.Now().Add(11 * time.Minute)

	renewed, err := p.Renew(context.Background(), false)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if !renewed {
		t.Fatal("Renew(false) with 9min token: tokenRenewed must be true")
	}
	if oidcCalls.Load() != 1 {
		t.Fatalf("Renew(false) with 9min token: CreateToken called %d times; want 1", oidcCalls.Load())
	}
}

func TestRenewTrueAlwaysCallsBoth(t *testing.T) {
	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(oidcSrv.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)
	p.cachedKey = "existing-key"
	p.credExpiry = time.Now().Add(2 * time.Hour)

	renewed, err := p.Renew(context.Background(), true)
	if err != nil {
		t.Fatalf("Renew(true): %v", err)
	}
	if !renewed {
		t.Fatal("Renew(true): tokenRenewed must be true")
	}
	if oidcCalls.Load() != 1 {
		t.Fatalf("Renew(true): CreateToken called %d times; want 1", oidcCalls.Load())
	}
	if credCalls.Load() != 1 {
		t.Fatalf("Renew(true): GetRoleCredentials called %d times; want 1", credCalls.Load())
	}
}

func TestDeadlinesReflectsFields(t *testing.T) {
	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	tokExpiry := time.Now().Add(30 * time.Minute).Truncate(time.Second)
	regExpiry := time.Now().Add(365 * 24 * time.Hour).Truncate(time.Second)

	sec := SSOSecret{
		AccessToken:           "tok",
		ExpiresAt:             tokExpiry.UTC().Format(time.RFC3339),
		RefreshToken:          "ref",
		ClientId:              "cid",
		ClientSecret:          "csec",
		RegistrationExpiresAt: regExpiry.UTC().Format(time.RFC3339),
		Region:                "us-east-1",
		StartUrl:              "https://example.awsapps.com/start",
		AccountId:             "123456789012",
		RoleName:              "TestRole",
	}
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)

	dl := p.Deadlines()
	if !dl.AccessToken.Equal(tokExpiry.UTC()) {
		t.Errorf("Deadlines.AccessToken = %v; want %v", dl.AccessToken, tokExpiry.UTC())
	}
	if !dl.ClientRegistration.Equal(regExpiry.UTC()) {
		t.Errorf("Deadlines.ClientRegistration = %v; want %v", dl.ClientRegistration, regExpiry.UTC())
	}
	if !dl.RoleCredentials.IsZero() {
		t.Errorf("Deadlines.RoleCredentials = %v; want zero", dl.RoleCredentials)
	}

	if _, _, _, err := p.GetRoleCredentials(context.Background()); err != nil {
		t.Fatalf("GetRoleCredentials: %v", err)
	}

	dl2 := p.Deadlines()
	if dl2.RoleCredentials.IsZero() {
		t.Error("Deadlines.RoleCredentials must be non-zero after GetRoleCredentials")
	}
}

func TestDocumentAfterRenewal(t *testing.T) {
	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(oidcSrv.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(9 * time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)

	if _, err := p.Renew(context.Background(), false); err != nil {
		t.Fatalf("Renew: %v", err)
	}

	doc := p.Document()
	if doc.AccessToken != "renewed-tok" {
		t.Errorf("Document.AccessToken = %q; want %q", doc.AccessToken, "renewed-tok")
	}
	if doc.ExpiresAt == "" {
		t.Error("Document.ExpiresAt must not be empty after renewal")
	}
	parsed, err := time.Parse(time.RFC3339, doc.ExpiresAt)
	if err != nil {
		t.Fatalf("Document.ExpiresAt %q: %v", doc.ExpiresAt, err)
	}
	if time.Until(parsed) < 59*time.Minute {
		t.Errorf("Document.ExpiresAt = %v; want ~1 hour from now", parsed)
	}
}

func TestReplaceSecretResetsDeadlines(t *testing.T) {
	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	sec := baseSec(oidcSrv.URL, ssoCreds.URL)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)

	if _, _, _, err := p.GetRoleCredentials(context.Background()); err != nil {
		t.Fatalf("GetRoleCredentials: %v", err)
	}

	if p.Deadlines().RoleCredentials.IsZero() {
		t.Fatal("credExpiry must be set after GetRoleCredentials")
	}

	newExpiry := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	fresh := SSOSecret{
		AccessToken: "fresh-tok",
		ExpiresAt:   newExpiry.UTC().Format(time.RFC3339),
		Region:      "us-east-1",
		StartUrl:    "https://example.awsapps.com/start",
		AccountId:   "123456789012",
		RoleName:    "TestRole",
	}
	p.ReplaceSecret(fresh, func(string) {})

	dl := p.Deadlines()
	if !dl.RoleCredentials.IsZero() {
		t.Error("ReplaceSecret must reset RoleCredentials deadline to zero")
	}
	if !dl.AccessToken.Equal(newExpiry.UTC()) {
		t.Errorf("Deadlines.AccessToken = %v; want %v", dl.AccessToken, newExpiry.UTC())
	}
	if !dl.ClientRegistration.IsZero() {
		t.Errorf("Deadlines.ClientRegistration = %v; want zero (empty RegistrationExpiresAt)", dl.ClientRegistration)
	}

	empty := SSOSecret{
		AccessToken: "empty-expiry-tok",
		Region:      "us-east-1",
		StartUrl:    "https://example.awsapps.com/start",
		AccountId:   "123456789012",
		RoleName:    "TestRole",
	}
	p.ReplaceSecret(empty, func(string) {})
	dl2 := p.Deadlines()
	if !dl2.AccessToken.IsZero() {
		t.Errorf("Deadlines.AccessToken = %v; want zero when ExpiresAt is empty", dl2.AccessToken)
	}
}

func TestObserverFiresOncePerCreateToken(t *testing.T) {
	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(oidcSrv.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)

	var observerCalls atomic.Int32
	var lastDoc SSOSecret
	p.SetTokenObserver(func(doc SSOSecret) {
		observerCalls.Add(1)
		lastDoc = doc
	})

	_, _, _, err := p.GetRoleCredentials(context.Background())
	if err != nil {
		t.Fatalf("GetRoleCredentials: %v", err)
	}
	if observerCalls.Load() != 1 {
		t.Fatalf("observer calls = %d after first CreateToken; want 1", observerCalls.Load())
	}
	if lastDoc.AccessToken == "" {
		t.Fatal("observer doc has empty AccessToken")
	}

	_, _, _, err = p.GetRoleCredentials(context.Background())
	if err != nil {
		t.Fatalf("GetRoleCredentials (cached): %v", err)
	}
	if observerCalls.Load() != 1 {
		t.Fatalf("observer calls = %d after cached hit; want 1", observerCalls.Load())
	}
}

func TestObserverNotCalledOnFailure(t *testing.T) {
	srv500 := fakeOIDC500Server(t)
	defer srv500.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(srv500.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: srv500.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)

	var observerCalls atomic.Int32
	p.SetTokenObserver(func(SSOSecret) { observerCalls.Add(1) })

	_, _, err := p.accessToken(context.Background())
	if err == nil {
		t.Fatal("accessToken: want error, got nil")
	}
	if observerCalls.Load() != 0 {
		t.Fatalf("observer calls = %d after failed CreateToken; want 0", observerCalls.Load())
	}
}

func TestObserverNotCalledOnCacheHit(t *testing.T) {
	var oidcCalls atomic.Int32
	oidcSrv := fakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()

	var credCalls atomic.Int32
	ssoCreds := fakeSSOCredsServer(t, &credCalls)
	defer ssoCreds.Close()

	sec := baseSec(oidcSrv.URL, ssoCreds.URL)
	sec.ExpiresAt = time.Now().Add(11 * time.Minute).UTC().Format(time.RFC3339)
	endpts := SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	}
	p := NewProvider(sec, func(string) {}, endpts)
	p.cachedKey = "existing"
	p.credExpiry = time.Now().Add(11 * time.Minute)

	var observerCalls atomic.Int32
	p.SetTokenObserver(func(SSOSecret) { observerCalls.Add(1) })

	_, _, _, err := p.GetRoleCredentials(context.Background())
	if err != nil {
		t.Fatalf("GetRoleCredentials: %v", err)
	}
	if observerCalls.Load() != 0 {
		t.Fatalf("observer calls = %d on cache hit; want 0", observerCalls.Load())
	}
}
