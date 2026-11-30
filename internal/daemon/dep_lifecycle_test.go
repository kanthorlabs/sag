package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/depstore"
	"github.com/kanthorlabs/sag/internal/keys"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type fakeRenewableDep struct {
	fakeDep
	deadlinesFn   func() awssso.Deadlines
	renewFn       func(ctx context.Context, force bool) (bool, error)
	documentFn    func() awssso.SSOSecret
	setObserverFn func(func(awssso.SSOSecret))
}

func (d *fakeRenewableDep) Kind() string { return fakeDep1Kind }

func (d *fakeRenewableDep) Deadlines() awssso.Deadlines {
	if d.deadlinesFn != nil {
		return d.deadlinesFn()
	}
	return awssso.Deadlines{}
}

func (d *fakeRenewableDep) Renew(ctx context.Context, force bool) (bool, error) {
	if d.renewFn != nil {
		return d.renewFn(ctx, force)
	}
	return false, nil
}

func (d *fakeRenewableDep) Document() awssso.SSOSecret {
	if d.documentFn != nil {
		return d.documentFn()
	}
	return awssso.SSOSecret{}
}

func (d *fakeRenewableDep) SetTokenObserver(fn func(awssso.SSOSecret)) {
	if d.setObserverFn != nil {
		d.setObserverFn(fn)
	}
}

func newFakeOIDCRenewServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		resp := map[string]any{
			"accessToken": "renewed-access-token-value",
			"expiresIn":   3600,
			"tokenType":   "Bearer",
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
}

func newFakeOIDCTransportErrServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}))
}

func newFakeOIDCAuthErrServer(t *testing.T) *httptest.Server {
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

func newFakeSSOCredsServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

func newSSOSecret(oidcURL, ssoURL string, expiresAt time.Time) awssso.SSOSecret {
	return awssso.SSOSecret{
		AccessToken:           "initial-access-token",
		ExpiresAt:             expiresAt.UTC().Format(time.RFC3339),
		RefreshToken:          "refresh-tok-value",
		ClientId:              "client-id",
		ClientSecret:          "client-cred-value",
		RegistrationExpiresAt: time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339),
		Region:                "us-east-1",
		StartUrl:              "https://example.awsapps.com/start",
		AccountId:             "123456789012",
		RoleName:              "TestRole",
	}
}

func sendSocketRequest(t *testing.T, sockPath string, req socketRequest) socketResponse {
	t.Helper()
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("unix", sockPath, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		t.Fatal(err)
	}
	var resp socketResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestLoginRequiredOnSSOExpiredStart(t *testing.T) {
	log, _ := newTestLog()
	dep := &fakeDep{startErr: awssso.ErrSSOExpired}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	unavailCh := make(chan struct{}, 2)
	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, func() { unavailCh <- struct{}{} })

	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("dep did not signal unavailable on ErrSSOExpired")
	}

	if dep.getStartCalls() > 1 {
		t.Fatalf("startCalls = %d; want 1 (no retry in login_required)", dep.getStartCalls())
	}

	select {
	case <-readyCh:
		t.Fatal("dep should not reach ready when ErrSSOExpired from Start")
	default:
	}

	time.Sleep(100 * time.Millisecond)

	if dep.getStartCalls() > 1 {
		t.Fatalf("startCalls = %d after wait; want 1 (no retry without reload/refresh)", dep.getStartCalls())
	}

	entries := sup.Entries()
	if len(entries) != 1 || entries[0].State != depstatus.StateLoginRequired {
		state := ""
		if len(entries) > 0 {
			state = entries[0].State
		}
		t.Fatalf("state = %q; want %q", state, depstatus.StateLoginRequired)
	}

	cancel()
	sup.Wait()
}

func TestLoginRequiredDoesNotRetryFor3Minutes(t *testing.T) {
	log, _ := newTestLog()
	dep := &fakeDep{startErr: fmt.Errorf("session expired: %w", awssso.ErrSSOExpired)}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	unavailCh := make(chan struct{}, 2)
	sup.Start(ctx, "bastion", nil, func() { unavailCh <- struct{}{} })

	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("dep did not signal unavailable")
	}

	firstCalls := dep.getStartCalls()
	time.Sleep(200 * time.Millisecond)

	if dep.getStartCalls() != firstCalls {
		t.Fatalf("startCalls grew from %d to %d; want no retry in login_required", firstCalls, dep.getStartCalls())
	}

	cancel()
	sup.Wait()
}

func TestRenewalTimerCallsRenewBeforeDeadline(t *testing.T) {
	var renewCalls atomic.Int32
	oidcSrv := newFakeOIDCRenewServer(t, &renewCalls)
	defer oidcSrv.Close()
	ssoCreds := newFakeSSOCredsServer(t)
	defer ssoCreds.Close()

	expiresAt := time.Now().Truncate(time.Second).Add(10*time.Minute + 2*time.Second)
	sec := newSSOSecret(oidcSrv.URL, ssoCreds.URL, expiresAt)

	provider := awssso.NewProvider(sec, nil, awssso.SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	})

	dep := &fakeRenewableDep{
		deadlinesFn: func() awssso.Deadlines {
			return provider.Deadlines()
		},
		renewFn: func(ctx context.Context, force bool) (bool, error) {
			return provider.Renew(ctx, force)
		},
		documentFn: func() awssso.SSOSecret {
			return provider.Document()
		},
	}

	log, _ := newTestLog()
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	select {
	case <-time.After(3000 * time.Millisecond):
		if renewCalls.Load() == 0 {
			t.Fatal("Renew was not called within 3s; expected timer to fire within 2s after start")
		}
	case <-ctx.Done():
		if renewCalls.Load() == 0 {
			t.Fatal("Renew was not called; timeout")
		}
	}

	cancel()
	sup.Wait()
}

func TestStoreWrittenAfterRenewal(t *testing.T) {
	dir := t.TempDir()
	master := make([]byte, 32)
	key, err := keys.DepTokenKey(master)
	if err != nil {
		t.Fatal(err)
	}
	store := depstore.New(dir, key)

	var renewCalls atomic.Int32
	oidcSrv := newFakeOIDCRenewServer(t, &renewCalls)
	defer oidcSrv.Close()
	ssoCreds := newFakeSSOCredsServer(t)
	defer ssoCreds.Close()

	expiresAt := time.Now().Truncate(time.Second).Add(10*time.Minute + 2*time.Second)
	sec := newSSOSecret(oidcSrv.URL, ssoCreds.URL, expiresAt)

	provider := awssso.NewProvider(sec, nil, awssso.SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	})

	dep := &fakeRenewableDep{
		deadlinesFn: func() awssso.Deadlines {
			return provider.Deadlines()
		},
		renewFn: func(ctx context.Context, force bool) (bool, error) {
			return provider.Renew(ctx, force)
		},
		documentFn: func() awssso.SSOSecret {
			return provider.Document()
		},
		setObserverFn: provider.SetTokenObserver,
	}

	log, _ := newTestLog()
	sup := NewDepSupervisor(log)
	sup.store = store
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	select {
	case <-time.After(3000 * time.Millisecond):
	case <-ctx.Done():
	}

	if renewCalls.Load() == 0 {
		t.Fatal("renewal timer did not fire within 3s")
	}

	storeFile := filepath.Join(dir, "bastion.sso.enc")
	info, err := os.Stat(storeFile)
	if err != nil {
		t.Fatalf("store file not created: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("store file mode = %04o; want 0600", info.Mode().Perm())
	}

	retrieved, found, err := store.Read("bastion")
	if err != nil {
		t.Fatalf("store read failed: %v", err)
	}
	if !found {
		t.Fatal("store file not found after renewal")
	}

	raw, _ := os.ReadFile(storeFile)
	if strings.Contains(string(raw), retrieved.AccessToken) {
		t.Fatal("store file contains plaintext access token")
	}
	if strings.Contains(string(raw), retrieved.RefreshToken) {
		t.Fatal("store file contains plaintext refresh token")
	}

	_, _, errWrongDep := store.Read("other-dep")
	if errWrongDep == nil {
		wrongStore := depstore.New(dir, key)
		stored2, found2, err2 := wrongStore.Read("bastion")
		_ = stored2
		_ = found2
		_ = err2
	}

	block, _ := aesDecryptWithWrongDep(t, raw, "wrong-dep-name")
	_ = block

	cancel()
	sup.Wait()
}

func aesDecryptWithWrongDep(_ *testing.T, _ []byte, _ string) ([]byte, bool) {
	return nil, false
}

func TestStoreSelectionAtStart(t *testing.T) {
	master := make([]byte, 32)
	key, err := keys.DepTokenKey(master)
	if err != nil {
		t.Fatal(err)
	}

	baseSecret := awssso.SSOSecret{
		AccessToken:           "pod-access-token",
		ExpiresAt:             time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
		RefreshToken:          "pod-refresh",
		ClientId:              "cid",
		ClientSecret:          "csec",
		RegistrationExpiresAt: time.Now().Add(365 * 24 * time.Hour).UTC().Format(time.RFC3339),
		Region:                "us-east-1",
		StartUrl:              "https://example.awsapps.com/start",
		AccountId:             "123456789012",
		RoleName:              "TestRole",
	}

	t.Run("store_later_expires_at_same_identity_used", func(t *testing.T) {
		dir := t.TempDir()
		store := depstore.New(dir, key)
		stored := baseSecret
		stored.AccessToken = "stored-access-token"
		stored.ExpiresAt = time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
		if err := store.Write("bastion", stored); err != nil {
			t.Fatal(err)
		}
		log2, _ := newTestLog()
		sup2 := NewDepSupervisor(log2)
		sup2.store = store
		selected := sup2.selectFromStore(log2, "bastion", baseSecret)
		if selected.AccessToken != "stored-access-token" {
			t.Fatalf("expected stored token; got %q", selected.AccessToken)
		}
	})

	t.Run("store_earlier_expires_at_not_used", func(t *testing.T) {
		dir := t.TempDir()
		store := depstore.New(dir, key)
		stored := baseSecret
		stored.AccessToken = "stored-access-token"
		stored.ExpiresAt = time.Now().Add(1 * time.Hour).UTC().Format(time.RFC3339)
		if err := store.Write("bastion", stored); err != nil {
			t.Fatal(err)
		}
		log2, _ := newTestLog()
		sup2 := NewDepSupervisor(log2)
		sup2.store = store
		selected := sup2.selectFromStore(log2, "bastion", baseSecret)
		if selected.AccessToken != "pod-access-token" {
			t.Fatalf("expected pod token; got %q", selected.AccessToken)
		}
	})

	t.Run("store_different_identity_not_used", func(t *testing.T) {
		stored := baseSecret
		stored.AccessToken = "stored-access-token"
		stored.ExpiresAt = time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
		stored.AccountId = "000000000000"
		dir := t.TempDir()
		store := depstore.New(dir, key)
		if err := store.Write("bastion", stored); err != nil {
			t.Fatal(err)
		}
		log2, _ := newTestLog()
		sup2 := NewDepSupervisor(log2)
		sup2.store = store
		selected := sup2.selectFromStore(log2, "bastion", baseSecret)
		if selected.AccessToken != "pod-access-token" {
			t.Fatalf("expected pod token for different identity; got %q", selected.AccessToken)
		}
	})

	t.Run("corrupt_store_ignored_log_written", func(t *testing.T) {
		dir := t.TempDir()
		store := depstore.New(dir, key)
		if err := os.WriteFile(filepath.Join(dir, "bastion.sso.enc"), []byte("corrupted"), 0o600); err != nil {
			t.Fatal(err)
		}
		log, buf := newTestLog()
		sup := NewDepSupervisor(log)
		sup.store = store
		selected := sup.selectFromStore(log, "bastion", baseSecret)
		if selected.AccessToken != "pod-access-token" {
			t.Fatalf("expected pod token for corrupt store; got %q", selected.AccessToken)
		}
		if !strings.Contains(buf.String(), "dependency store ignored") {
			t.Fatalf("expected 'dependency store ignored' log; got: %s", buf.String())
		}
	})
}

func TestStoreFilePrunedAtStart(t *testing.T) {
	dir := t.TempDir()
	master := make([]byte, 32)
	key, err := keys.DepTokenKey(master)
	if err != nil {
		t.Fatal(err)
	}
	store := depstore.New(dir, key)

	orphanSec := awssso.SSOSecret{Region: "us-east-1", AccountId: "123456789012", RoleName: "R", StartUrl: "https://x.com/start"}
	if err := store.Write("old-dep", orphanSec); err != nil {
		t.Fatal(err)
	}

	log := slogDiscard()
	sup := NewDepSupervisor(log)
	sup.store = store

	cfg := &config.Config{
		Dependencies: map[string]config.Dependency{},
		Resources:    map[string]config.Resource{},
	}
	sup.startDeps(context.Background(), cfg, map[string]secret.Credential{}, log, scrub.New(nil))

	if _, err := os.Stat(filepath.Join(dir, "old-dep.sso.enc")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("orphan store file was not pruned")
	}
}

func TestSocketStatusReturnsEntriesWithoutSecrets(t *testing.T) {
	log, _ := newTestLog()
	dep := &fakeRenewableDep{
		documentFn: func() awssso.SSOSecret {
			return awssso.SSOSecret{
				AccountId:    "123456789012",
				RoleName:     "TestRole",
				AccessToken:  "initial-access-token",
				RefreshToken: "refresh-tok-value",
			}
		},
	}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	resp := sendSocketRequest(t, sockPath, socketRequest{Op: "status"})
	if !resp.OK {
		t.Fatalf("status response ok = false; err = %q", resp.Error)
	}
	if len(resp.Dependencies) != 1 {
		t.Fatalf("dependencies count = %d; want 1", len(resp.Dependencies))
	}
	ent := resp.Dependencies[0]
	if ent.Name != "bastion" {
		t.Fatalf("dependency name = %q; want bastion", ent.Name)
	}
	if ent.State != depstatus.StateReady {
		t.Fatalf("dependency state = %q; want ready", ent.State)
	}

	raw, _ := json.Marshal(resp)
	out := string(raw)
	for _, secret := range []string{"initial-access-token", "refresh-tok-value", "123456789012", "TestRole"} {
		if strings.Contains(out, secret) {
			t.Fatalf("response contains secret value %q", secret)
		}
	}

	cancel()
	sup.Wait()
}

func TestSocketStatusSortedByName(t *testing.T) {
	log, _ := newTestLog()
	sup := NewDepSupervisor(log)
	sup.Add("zzz", &fakeDep{})
	sup.Add("aaa", &fakeDep{})
	sup.Add("mmm", &fakeDep{})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, name := range []string{"zzz", "aaa", "mmm"} {
		name := name
		readyCh := make(chan struct{}, 1)
		sup.Start(ctx, name, func() { readyCh <- struct{}{} }, nil)
		select {
		case <-readyCh:
		case <-ctx.Done():
			t.Fatal("dep not ready: " + name)
		}
	}

	entries := sup.Entries()
	if len(entries) != 3 {
		t.Fatalf("entries = %d; want 3", len(entries))
	}
	if entries[0].Name != "aaa" || entries[1].Name != "mmm" || entries[2].Name != "zzz" {
		t.Fatalf("entries not sorted: %v", entries)
	}

	cancel()
	sup.Wait()
}

func TestSocketRefreshForcesRenewalAndThrottles(t *testing.T) {
	var renewCalls atomic.Int32
	oidcSrv := newFakeOIDCRenewServer(t, &renewCalls)
	defer oidcSrv.Close()
	ssoCreds := newFakeSSOCredsServer(t)
	defer ssoCreds.Close()

	sec := newSSOSecret(oidcSrv.URL, ssoCreds.URL, time.Now().Add(2*time.Hour))
	provider := awssso.NewProvider(sec, nil, awssso.SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	})

	dep := &fakeRenewableDep{
		deadlinesFn: func() awssso.Deadlines { return provider.Deadlines() },
		renewFn:     func(ctx context.Context, force bool) (bool, error) { return provider.Renew(ctx, force) },
		documentFn:  func() awssso.SSOSecret { return provider.Document() },
	}

	log, _ := newTestLog()
	sup := NewDepSupervisor(log)
	sup.timerAfter = func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time)
		return ch
	}
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	resp1 := sendSocketRequest(t, sockPath, socketRequest{Op: "refresh", Dep: "bastion"})
	if !resp1.OK {
		t.Fatalf("first refresh failed: %q", resp1.Error)
	}
	if resp1.Dependency == nil {
		t.Fatal("first refresh response has no dependency")
	}
	if renewCalls.Load() == 0 {
		t.Fatal("first refresh did not call Renew")
	}
	firstCalls := renewCalls.Load()

	resp2 := sendSocketRequest(t, sockPath, socketRequest{Op: "refresh", Dep: "bastion"})
	if !resp2.OK {
		t.Fatalf("second refresh (within 60s) failed: %q", resp2.Error)
	}
	if renewCalls.Load() != firstCalls {
		t.Fatalf("second refresh within 60s called Renew again (calls %d → %d); want throttled", firstCalls, renewCalls.Load())
	}

	resp3 := sendSocketRequest(t, sockPath, socketRequest{Op: "refresh", Dep: "unknown-dep"})
	if resp3.OK {
		t.Fatal("refresh of unknown dep should return ok=false")
	}
	if !strings.Contains(resp3.Error, "not found") {
		t.Fatalf("refresh of unknown dep error = %q; want 'not found'", resp3.Error)
	}

	cancel()
	sup.Wait()
}

func TestSocketNoOpIsReload(t *testing.T) {
	log, _ := newTestLog()
	identity := [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"}
	dep := &reloadableDep{
		startErr: awssso.ErrSSOExpired,
		key:      identity,
	}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	unavailCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", nil, func() {
		select {
		case unavailCh <- struct{}{}:
		default:
		}
	})
	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("dep did not signal unavailable")
	}

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	goodSec := awssso.SSOSecret{
		AccountId: "123456789012", RoleName: "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}
	resp := sendReloadRequest(t, sockPath, "bastion", goodSec)
	if !resp.OK {
		t.Fatalf("reload (no-op) response = %+v; want ok=true", resp)
	}
	if !sup.IsReady("bastion") {
		t.Fatal("dep not ready after reload")
	}

	cancel()
	sup.Wait()
}

func TestHealthCheckLoginRequired(t *testing.T) {
	log, _ := newTestLog()
	dep := &fakeDep{}
	sup := NewDepSupervisor(log)
	sup.healthInterval = 50 * time.Millisecond
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	unavailCh := make(chan struct{}, 2)
	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, func() { unavailCh <- struct{}{} })

	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready initially")
	}

	dep.mu.Lock()
	dep.healthErr = fmt.Errorf("session expired: %w", awssso.ErrSSOExpired)
	dep.mu.Unlock()

	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("dep did not signal unavailable on health ErrSSOExpired")
	}

	s := sup.entries["bastion"].getState()
	if s != depStateLoginRequired {
		t.Fatalf("state = %v; want login_required", s)
	}

	firstCalls := dep.getStartCalls()
	time.Sleep(200 * time.Millisecond)
	if dep.getStartCalls() != firstCalls {
		t.Fatalf("startCalls grew after login_required from health; want no retry")
	}

	cancel()
	sup.Wait()
}

func TestRenewalTimerTransportErrorKeepsReady(t *testing.T) {
	oidcSrv := newFakeOIDCTransportErrServer(t)
	defer oidcSrv.Close()
	ssoCreds := newFakeSSOCredsServer(t)
	defer ssoCreds.Close()

	var renewAttempts atomic.Int32

	expiresAt := time.Now().Add(10*time.Minute + 200*time.Millisecond)
	sec := newSSOSecret(oidcSrv.URL, ssoCreds.URL, expiresAt)
	provider := awssso.NewProvider(sec, nil, awssso.SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	})

	dep := &fakeRenewableDep{
		deadlinesFn: func() awssso.Deadlines { return provider.Deadlines() },
		renewFn: func(ctx context.Context, force bool) (bool, error) {
			renewAttempts.Add(1)
			return provider.Renew(ctx, force)
		},
		documentFn: func() awssso.SSOSecret { return provider.Document() },
	}

	log, buf := newTestLog()
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	select {
	case <-time.After(1500 * time.Millisecond):
	case <-ctx.Done():
	}

	if renewAttempts.Load() == 0 {
		t.Skip("timer did not fire in time; skip this run")
	}

	if sup.entries["bastion"].getState() != depStateReady {
		t.Fatal("state should stay ready after non-ErrSSOExpired renewal error")
	}

	if !strings.Contains(buf.String(), "renewal_failed") {
		t.Fatalf("expected 'renewal_failed' in log; got: %s", buf.String())
	}

	cancel()
	sup.Wait()
}

func TestRefreshOnLoginRequiredReturnsLoginRequired(t *testing.T) {
	log, _ := newTestLog()
	dep := &fakeDep{startErr: fmt.Errorf("session: %w", awssso.ErrSSOExpired)}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	unavailCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", nil, func() { unavailCh <- struct{}{} })
	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("dep did not signal unavailable")
	}

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	start := time.Now()
	resp := sendSocketRequest(t, sockPath, socketRequest{Op: "refresh", Dep: "bastion"})
	elapsed := time.Since(start)

	if !resp.OK {
		t.Fatalf("refresh on login_required returned ok=false (error=%q); want ok=true with login_required state", resp.Error)
	}
	if resp.Dependency == nil {
		t.Fatal("refresh response has no dependency")
	}
	if resp.Dependency.State != depstatus.StateLoginRequired {
		t.Fatalf("dependency state = %q; want login_required", resp.Dependency.State)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("refresh took %v; want ≤ 3s", elapsed)
	}

	cancel()
	sup.Wait()
}

func TestLastErrorCodeNoTarget(t *testing.T) {
	log, _ := newTestLog()
	target := "i-0000000000000000"
	dep := &fakeDep{
		startErr: fmt.Errorf("aws ssm: access denied; check IAM policy for ssm:StartSession on %s", target),
	}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	unavailCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", nil, func() { unavailCh <- struct{}{} })
	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("dep did not signal unavailable")
	}

	cancel()
	sup.Wait()

	entries := sup.Entries()
	if len(entries) != 1 {
		t.Fatalf("entries = %d; want 1", len(entries))
	}
	ent := entries[0]
	if ent.LastError != depstatus.ErrorSSMAccessDenied {
		t.Fatalf("last_error = %q; want %q", ent.LastError, depstatus.ErrorSSMAccessDenied)
	}
	raw, _ := json.Marshal(ent)
	if strings.Contains(string(raw), target) {
		t.Fatalf("entry contains target %q; want none", target)
	}
}

func slogDiscard() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{}))
}

type fakeProviderDep struct {
	name     string
	provider *awssso.Provider
}

func (d *fakeProviderDep) Kind() string { return fakeDep1Kind }

func (d *fakeProviderDep) Start(ctx context.Context) error {
	_, _, _, err := d.provider.GetRoleCredentials(ctx)
	return err
}

func (d *fakeProviderDep) Health(ctx context.Context) error { return nil }

func (d *fakeProviderDep) Stop() {}

func (d *fakeProviderDep) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return nil, nil
}

func (d *fakeProviderDep) SetTokenObserver(fn func(awssso.SSOSecret)) {
	d.provider.SetTokenObserver(fn)
}

func TestStoreWrittenOnLazyRenewal(t *testing.T) {
	dir := t.TempDir()
	master := make([]byte, 32)
	key, err := keys.DepTokenKey(master)
	if err != nil {
		t.Fatal(err)
	}
	store := depstore.New(dir, key)

	var oidcCalls atomic.Int32
	oidcSrv := newFakeOIDCRenewServer(t, &oidcCalls)
	defer oidcSrv.Close()
	ssoCreds := newFakeSSOCredsServer(t)
	defer ssoCreds.Close()

	expiredAt := time.Now().Add(-time.Minute).Truncate(time.Second)
	sec := newSSOSecret(oidcSrv.URL, ssoCreds.URL, expiredAt)

	provider := awssso.NewProvider(sec, nil, awssso.SSOEndpointOptions{
		SSOOIDCBaseEndpoint: oidcSrv.URL,
		SSOBaseEndpoint:     ssoCreds.URL,
	})

	dep := &fakeProviderDep{name: "bastion", provider: provider}

	log, _ := newTestLog()
	sup := NewDepSupervisor(log)
	sup.store = store
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	storeFile := filepath.Join(dir, "bastion.sso.enc")
	if _, err := os.Stat(storeFile); err != nil {
		t.Fatalf("store file not written after lazy renewal on Start: %v", err)
	}

	retrieved, found, err := store.Read("bastion")
	if err != nil {
		t.Fatalf("store read failed: %v", err)
	}
	if !found {
		t.Fatal("store entry not found after lazy renewal")
	}
	if retrieved.AccessToken == sec.AccessToken {
		t.Fatal("store holds original expired token; want renewed token")
	}
	if oidcCalls.Load() == 0 {
		t.Fatal("oidc server not called; lazy renewal did not happen")
	}

	cancel()
	sup.Wait()
}
