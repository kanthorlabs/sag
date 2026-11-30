package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type fixedStartErrDep struct {
	reloadableDep
	err error
}

func (d *fixedStartErrDep) Start(_ context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.startCalls++
	return d.err
}

func (d *fixedStartErrDep) ReplaceSecret(sec awssso.SSOSecret) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.key = [4]string{sec.AccountId, sec.RoleName, sec.Region, sec.StartUrl}
}

func reloadOutcomeSecret() awssso.SSOSecret {
	return awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}
}

func sendReloadWithin(t *testing.T, sockPath, dep string, sec awssso.SSOSecret, limit time.Duration) (reloadResponse, time.Duration) {
	t.Helper()
	raw, err := json.Marshal(sec)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(socketRequest{Dep: dep, Secret: base64.StdEncoding.EncodeToString(raw)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(limit)); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		t.Fatal(err)
	}
	var resp reloadResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		t.Fatalf("no reload response within %s: %v", limit, err)
	}
	return resp, time.Since(began)
}

func startReloadOutcomeServer(t *testing.T, ctx context.Context, dep *fixedStartErrDep) string {
	t.Helper()
	log, _ := newTestLog()
	sup := NewDepSupervisor(log)
	sup.Add("dep1", dep)
	sup.Start(ctx, "dep1", nil, nil)
	sockPath := tempReloadSock(t)
	srv := NewReloadServer(sockPath, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sockPath)
	return sockPath
}

func TestReloadWithDeadTokenAnswersLoginRequired(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sec := reloadOutcomeSecret()
	dep := &fixedStartErrDep{err: awssso.ErrSSOExpired}
	dep.key = [4]string{sec.AccountId, sec.RoleName, sec.Region, sec.StartUrl}
	sockPath := startReloadOutcomeServer(t, ctx, dep)

	resp, _ := sendReloadWithin(t, sockPath, "dep1", sec, 5*time.Second)
	if resp.OK {
		t.Fatal("reload with a dead token answered ok=true; want ok=false")
	}
	if resp.Error != depstatus.ErrLoginRequired.Error() {
		t.Fatalf("reload error = %q; want %q", resp.Error, depstatus.ErrLoginRequired.Error())
	}
}

func TestReloadThatNeverBecomesReadyStopsAtTimeout(t *testing.T) {
	prev := reloadTimeout
	reloadTimeout = 300 * time.Millisecond
	t.Cleanup(func() { reloadTimeout = prev })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sec := reloadOutcomeSecret()
	dep := &fixedStartErrDep{err: errors.New("dial refused")}
	dep.key = [4]string{sec.AccountId, sec.RoleName, sec.Region, sec.StartUrl}
	sockPath := startReloadOutcomeServer(t, ctx, dep)

	resp, took := sendReloadWithin(t, sockPath, "dep1", sec, 5*time.Second)
	if resp.OK {
		t.Fatal("reload of a dependency that never becomes ready answered ok=true")
	}
	if resp.Error != context.DeadlineExceeded.Error() {
		t.Fatalf("reload error = %q; want %q", resp.Error, context.DeadlineExceeded.Error())
	}
	if took > 3*time.Second {
		t.Fatalf("reload answered after %s; want about %s", took, reloadTimeout)
	}
}
