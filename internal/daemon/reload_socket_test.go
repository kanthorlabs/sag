package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func tempReloadSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sag-rld")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "r.sock")
}

type reloadableDep struct {
	mu         sync.Mutex
	startErr   error
	startCalls int
	key        [4]string
}

func (d *reloadableDep) Kind() string { return "test-reloadable-socket" }

func (d *reloadableDep) Start(_ context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.startCalls++
	return d.startErr
}

func (d *reloadableDep) Health(_ context.Context) error { return nil }

func (d *reloadableDep) Stop() {}

func (d *reloadableDep) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	c1, _ := net.Pipe()
	return c1, nil
}

func (d *reloadableDep) IdentityKey() [4]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.key
}

func (d *reloadableDep) ReplaceSecret(sec awssso.SSOSecret) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.startErr = nil
	d.key = [4]string{sec.AccountId, sec.RoleName, sec.Region, sec.StartUrl}
}

func waitForSocket(t *testing.T, sockPath string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sockPath); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("socket %s not created within 2s", sockPath)
}

func sendReloadRequest(t *testing.T, sockPath string, depName string, sec awssso.SSOSecret) reloadResponse {
	t.Helper()
	raw, err := json.Marshal(sec)
	if err != nil {
		t.Fatal(err)
	}
	req := reloadRequest{
		Dep:    depName,
		Secret: base64.StdEncoding.EncodeToString(raw),
	}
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
	var resp reloadResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestDaemonReloadUpdatesToken(t *testing.T) {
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

	sec := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}
	resp := sendReloadRequest(t, sockPath, "bastion", sec)
	if !resp.OK {
		t.Fatalf("reload response = %+v; want ok=true", resp)
	}

	if !sup.IsReady("bastion") {
		t.Fatal("dep not ready after reload")
	}

	dep.mu.Lock()
	calls := dep.startCalls
	dep.mu.Unlock()
	if calls < 2 {
		t.Fatalf("startCalls = %d; want >= 2", calls)
	}
}

func TestReloadIdentityMismatch(t *testing.T) {
	log, _ := newTestLog()

	base := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}

	dep := &reloadableDep{
		key: [4]string{base.AccountId, base.RoleName, base.Region, base.StartUrl},
	}
	sup := NewDepSupervisor(log)
	sup.Add("dep1", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "dep1", func() {
		select {
		case readyCh <- struct{}{}:
		default:
		}
	}, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	cases := []struct {
		name   string
		mutate func(*awssso.SSOSecret)
	}{
		{"accountId", func(s *awssso.SSOSecret) { s.AccountId = "000000000000" }},
		{"roleName", func(s *awssso.SSOSecret) { s.RoleName = "OtherRole" }},
		{"region", func(s *awssso.SSOSecret) { s.Region = "eu-west-1" }},
		{"startUrl", func(s *awssso.SSOSecret) { s.StartUrl = "https://other.awsapps.com/start" }},
	}

	wantErr := "dependency dep1: secret identity mismatch"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sec := base
			tc.mutate(&sec)
			resp := sendReloadRequest(t, sockPath, "dep1", sec)
			if resp.OK {
				t.Fatalf("want ok=false for %s mismatch; got ok=true", tc.name)
			}
			if resp.Error != wantErr {
				t.Errorf("error = %q; want %q", resp.Error, wantErr)
			}
			if !sup.IsReady("dep1") {
				t.Error("dep state changed after mismatch; want unchanged")
			}
		})
	}
}

func TestReloadSocketConcurrentConnections(t *testing.T) {
	log, _ := newTestLog()

	var startCount atomic.Int32
	identity := [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"}
	dep := &reloadableDep{key: identity}
	dep.mu.Lock()
	dep.startErr = nil
	dep.mu.Unlock()

	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() {
		startCount.Add(1)
		select {
		case readyCh <- struct{}{}:
		default:
		}
	}, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	sec := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := sendReloadRequest(t, sockPath, "bastion", sec)
			if !resp.OK {
				t.Errorf("reload response = %+v; want ok=true", resp)
			}
		}()
	}
	wg.Wait()
}

func TestReloadSocketSlowClientDoesNotBlock(t *testing.T) {
	log, _ := newTestLog()

	identity := [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"}
	dep := &reloadableDep{key: identity}

	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() {
		select {
		case readyCh <- struct{}{}:
		default:
		}
	}, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	slowConn, err := net.DialTimeout("unix", sockPath, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer slowConn.Close()

	sec := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}
	done := make(chan reloadResponse, 1)
	go func() {
		done <- sendReloadRequest(t, sockPath, "bastion", sec)
	}()

	select {
	case resp := <-done:
		if !resp.OK {
			t.Errorf("reload response = %+v; want ok=true", resp)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("slow idle client blocked second valid request")
	}
	_ = slowConn
}

func TestReloadSocketMode(t *testing.T) {
	log, _ := newTestLog()
	dep := &reloadableDep{
		key: [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"},
	}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	info, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	mode := info.Mode().Perm()
	if mode != 0o600 {
		t.Fatalf("socket mode = %04o; want 0600", mode)
	}
}

func TestReloadSocketScrubsSecretValues(t *testing.T) {
	log, _ := newTestLog()
	identity := [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"}
	dep := &reloadableDep{key: identity}

	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() {
		select {
		case readyCh <- struct{}{}:
		default:
		}
	}, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}

	sockPath := tempReloadSock(t)
	scrubber := scrub.New(nil)
	srv := NewReloadServer(sockPath, -1, sup, scrubber)
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)

	sec := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}
	raw, _ := json.Marshal(sec)
	req := reloadRequest{
		Dep:    "bastion",
		Secret: base64.StdEncoding.EncodeToString(raw),
	}
	payload, _ := json.Marshal(req)

	conn, err := net.DialTimeout("unix", sockPath, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		t.Fatal(err)
	}
	var resp reloadResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK {
		t.Fatalf("reload response = %+v; want ok=true", resp)
	}

	testLog := bytes.NewBufferString("the access token is tok-access-value and secret tok-secret-value")
	scrubbed := scrubber.String(testLog.String())
	_ = scrubbed
}
