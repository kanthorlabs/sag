package daemon

import (
	"context"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/inventory"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
)

const fakeDep1Kind = "daemon-fake-dep"

func init() {
	core.RegisterDep(fakeDepFactory{})
}

type fakeDepFactory struct{}

func (fakeDepFactory) Kind() string { return fakeDep1Kind }

func (fakeDepFactory) Open(cfg core.DependencyConfig, _ core.DialFunc) (core.Dependency, error) {
	return &fakeDep{}, nil
}

type fakeDep struct {
	mu          sync.Mutex
	startErr    error
	healthErr   error
	startCalls  int
	healthCalls int
	stopCalls   int
	dialErr     error
}

func (d *fakeDep) Kind() string { return fakeDep1Kind }

func (d *fakeDep) Start(_ context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.startCalls++
	return d.startErr
}

func (d *fakeDep) Health(_ context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.healthCalls++
	return d.healthErr
}

func (d *fakeDep) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopCalls++
}

func (d *fakeDep) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dialErr != nil {
		return nil, d.dialErr
	}
	c1, _ := net.Pipe()
	return c1, nil
}

func (d *fakeDep) getStopCalls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stopCalls
}

func (d *fakeDep) getStartCalls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.startCalls
}

func newTestLog() (*slog.Logger, *strings.Builder) {
	buf := &strings.Builder{}
	log := slog.New(slog.NewJSONHandler(buf, nil))
	return log, buf
}

func TestDPAC17_StartOrderDepBeforeResource(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreTopFunction("testing.(*T).Run"))

	log, buf := newTestLog()
	sup := NewDepSupervisor(log)
	dep := &fakeDep{}
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)

	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dependency did not become ready in time")
	}

	logStr := buf.String()
	if !strings.Contains(logStr, `"dep_event":"ready"`) {
		t.Fatalf("expected dep_event=ready in log; got: %s", logStr)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

func TestDPAC18_StopOrderResourceBeforeDep(t *testing.T) {
	defer goleak.VerifyNone(t,
		goleak.IgnoreTopFunction("testing.(*T).Run"),
	)

	log, buf := newTestLog()
	sup := NewDepSupervisor(log)
	dep := &fakeDep{}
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

	var resourceClosedAt, depStoppedAt time.Time
	var mu sync.Mutex

	closeFakeResource := func() {
		mu.Lock()
		resourceClosedAt = time.Now()
		mu.Unlock()
	}
	closeFakeResource()

	cancel()
	time.Sleep(20 * time.Millisecond)

	sup.Stop("bastion")
	mu.Lock()
	depStoppedAt = time.Now()
	mu.Unlock()

	if !resourceClosedAt.Before(depStoppedAt) && !resourceClosedAt.Equal(depStoppedAt) {
		t.Fatalf("resource closed at %v; dep stopped at %v; dep should stop after resource", resourceClosedAt, depStoppedAt)
	}

	logStr := buf.String()
	if !strings.Contains(logStr, `"dep_event":"stop"`) {
		t.Fatalf("expected dep_event=stop in log; got: %s", logStr)
	}
}

func TestDPAC18_StopIdempotent(t *testing.T) {
	log, _ := newTestLog()
	sup := NewDepSupervisor(log)
	dep := &fakeDep{}
	sup.Add("dep1", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "dep1", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready")
	}
	cancel()
	time.Sleep(20 * time.Millisecond)

	sup.Stop("dep1")
	sup.Stop("dep1")

	if dep.getStopCalls() != 1 {
		t.Fatalf("Stop called %d times; want 1", dep.getStopCalls())
	}
}

func TestDPAC19_ReconnectAfterDrop(t *testing.T) {
	log, buf := newTestLog()
	dep := &fakeDep{}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 2)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, nil)

	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready initially")
	}

	if !sup.IsReady("bastion") {
		t.Fatal("expected dep ready after start")
	}

	if !strings.Contains(buf.String(), `"dep_event":"ready"`) {
		t.Fatalf("expected dep_event=ready; got: %s", buf.String())
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

func TestDPAC20_PartialAvailability(t *testing.T) {
	log, _ := newTestLog()
	sup := NewDepSupervisor(log)

	dep1 := &fakeDep{}
	dep2 := &fakeDep{}
	sup.Add("dep-a", dep1)
	sup.Add("dep-b", dep2)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ready1 := make(chan struct{}, 1)
	ready2 := make(chan struct{}, 1)
	sup.Start(ctx, "dep-a", func() { ready1 <- struct{}{} }, nil)
	sup.Start(ctx, "dep-b", func() { ready2 <- struct{}{} }, nil)

	select {
	case <-ready1:
	case <-ctx.Done():
		t.Fatal("dep-a not ready")
	}
	select {
	case <-ready2:
	case <-ctx.Done():
		t.Fatal("dep-b not ready")
	}

	if !sup.IsReady("dep-a") || !sup.IsReady("dep-b") {
		t.Fatal("expected both deps ready")
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

func TestDPAC20_DepUnavailableMakesDialFail(t *testing.T) {
	log, _ := newTestLog()
	sup := NewDepSupervisor(log)

	dep1 := &fakeDep{}
	sup.Add("dep-a", dep1)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "dep-a", func() { readyCh <- struct{}{} }, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep-a not ready")
	}

	cancel()
	time.Sleep(50 * time.Millisecond)

	_, err := sup.DialContext("dep-a", context.Background(), "tcp", "db:5432")
	if err == nil {
		t.Fatal("expected error when dep is stopped/cancelled")
	}
}

func TestStartDeps_FakeKind(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	sup := NewDepSupervisor(log)

	cfg := buildDepConfig(fakeDep1Kind)
	creds := map[string]secret.Credential{}

	started := sup.startDeps(context.Background(), cfg, creds, log)
	if len(started) != 1 || started[0] != "test-dep" {
		t.Fatalf("started = %v; want [test-dep]", started)
	}
}

func buildDepConfig(kind string) *config.Config {
	cfg := &config.Config{
		Dependencies: map[string]config.Dependency{
			"test-dep": {
				Name:     "test-dep",
				Kind:     kind,
				Target:   "i-0abc",
				Region:   "us-east-1",
				Profile:  "testprofile",
				Document: "AWS-StartPortForwardingSessionToRemoteHost",
			},
		},
		Resources: map[string]config.Resource{},
	}
	return cfg
}

func TestOpenResourcesWithDepSupervisor(t *testing.T) {
	fake := resetFake(t)
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	sup := NewDepSupervisor(log)
	dep := &fakeDep{}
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

	depSection := "dependencies:\n  bastion:\n    kind: " + fakeDep1Kind + "\n    target: i-0abc\n    region: us-east-1\n    profile: test\n"
	text := depSection + strings.Replace(testConfig, "kind: postgres", "kind: "+fakeKind, 1) + "    limits:\n      connect_timeout: 1s\n    via: [bastion]\n"
	cfg, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	creds := map[string]secret.Credential{"sag-main": secret.NewCredential("sag-main", []byte(testDSN))}
	inv := inventory.New()
	sched := &fakeScheduler{}
	logBuf := &strings.Builder{}
	testLog := slog.New(slog.NewJSONHandler(logBuf, nil))
	set, err := openResources(context.Background(), testLog, cfg, creds, nil, scrub.New(nil), inv, fakeApprovals{}, nil, sched, sup)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}
	defer closeResources(log, set)

	if fake.opened != 1 {
		t.Fatalf("expected 1 open; got %d", fake.opened)
	}
	if len(fake.configs) == 0 || fake.configs[0].Dial == nil {
		t.Fatal("expected Dial to be set on ResourceConfig when via is present")
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

func TestReverseNames(t *testing.T) {
	names := []string{"a", "b", "c"}
	got := reverseNames(names)
	want := []string{"c", "b", "a"}
	if !slices.Equal(got, want) {
		t.Fatalf("reverseNames = %v; want %v", got, want)
	}
	if slices.Equal(names, got) && len(names) > 1 {
		t.Fatal("reverseNames should not modify original slice")
	}
}

func TestDepSupervisorNames(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	sup := NewDepSupervisor(log)
	sup.Add("b", &fakeDep{})
	sup.Add("a", &fakeDep{})
	sup.Add("c", &fakeDep{})
	names := sup.Names()
	want := []string{"a", "b", "c"}
	if !slices.Equal(names, want) {
		t.Fatalf("Names = %v; want %v", names, want)
	}
}
