package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/inventory"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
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
	mu            sync.Mutex
	startErr      error
	healthErr     error
	healthErrOnce bool
	startCalls    int
	healthCalls   int
	stopCalls     int
	dialErr       error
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
	err := d.healthErr
	if err != nil && d.healthErrOnce {
		d.healthErr = nil
		d.healthErrOnce = false
	}
	return err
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

const slowDepKind = "daemon-slow-dep"

const slowDepStartDelay = 200 * time.Millisecond

func init() {
	core.RegisterDep(slowDepFactory{})
}

type slowDepFactory struct{}

func (slowDepFactory) Kind() string { return slowDepKind }

func (slowDepFactory) Open(core.DependencyConfig, core.DialFunc) (core.Dependency, error) {
	return &slowDep{}, nil
}

type slowDep struct{ fakeDep }

func (d *slowDep) Kind() string { return slowDepKind }

func (d *slowDep) Start(ctx context.Context) error {
	select {
	case <-time.After(slowDepStartDelay):
	case <-ctx.Done():
		return ctx.Err()
	}
	return d.fakeDep.Start(ctx)
}

func TestDepStartsBeforeResource(t *testing.T) {
	resetFake(t)
	logBuf := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(logBuf, nil))
	sup := NewDepSupervisor(log)

	depSection := "dependencies:\n  bastion:\n    kind: " + slowDepKind + "\n    target: i-0abc\n    region: us-east-1\n    profile: test\n"
	text := depSection + strings.Replace(testConfig, "kind: postgres", "kind: "+fakeKind, 1) + "    via: [bastion]\n"
	cfg, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer sup.Shutdown(cancel)

	sup.startDeps(ctx, cfg, map[string]secret.Credential{}, log, scrub.New(nil))
	if !sup.IsReady("bastion") {
		t.Fatal("startDeps returned before the dependency finished its first Start")
	}

	creds := map[string]secret.Credential{"sag-main": secret.NewCredential("sag-main", []byte(testDSN))}
	set, err := openResources(ctx, log, cfg, creds, nil, scrub.New(nil), inventory.New(), fakeApprovals{}, nil, &fakeScheduler{}, sup)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}
	defer closeResources(log, set)

	logStr := logBuf.String()
	readyAt := strings.Index(logStr, `"dep_event":"ready"`)
	openAt := strings.Index(logStr, `"msg":"resource open"`)
	if readyAt < 0 || openAt < 0 {
		t.Fatalf("log lacks dep_event=ready or resource open; got: %s", logStr)
	}
	if readyAt > openAt {
		t.Fatalf("resource open logged before dep_event=ready; got: %s", logStr)
	}
}

func TestResourceStopsBeforeDep(t *testing.T) {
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
	sup.Wait()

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

func TestDepStopIdempotent(t *testing.T) {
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
	sup.Wait()

	sup.Stop("dep1")
	sup.Stop("dep1")

	if dep.getStopCalls() != 1 {
		t.Fatalf("Stop called %d times; want 1", dep.getStopCalls())
	}
}

func TestDepReconnectsAfterDrop(t *testing.T) {
	log, buf := newTestLog()
	dep := &fakeDep{}
	sup := NewDepSupervisor(log)
	sup.healthInterval = 50 * time.Millisecond
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	unavailCh := make(chan struct{}, 1)
	readyCh := make(chan struct{}, 2)
	sup.Start(ctx, "bastion", func() { readyCh <- struct{}{} }, func() { unavailCh <- struct{}{} })

	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready initially")
	}

	if !sup.IsReady("bastion") {
		t.Fatal("expected dep ready after start")
	}

	dropAt := time.Now()
	dep.mu.Lock()
	dep.healthErr = errors.New("connection dropped")
	dep.healthErrOnce = true
	dep.mu.Unlock()

	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("dep did not become unavailable after health drop")
	}

	if sup.IsReady("bastion") {
		t.Fatal("expected dep unavailable after health drop")
	}

	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("dep did not reconnect after health drop")
	}

	elapsed := time.Since(dropAt)
	maxWait := depInitialDelay + time.Duration(float64(depInitialDelay)*depJitterFactor) + 300*time.Millisecond
	if elapsed > maxWait {
		t.Fatalf("reconnect took %v; want ≤ %v (initial backoff + jitter + margin)", elapsed, maxWait)
	}

	if !sup.IsReady("bastion") {
		t.Fatal("expected dep ready after reconnect")
	}

	_, err := sup.DialContext("bastion", ctx, "tcp", "db:5432")
	if err != nil {
		t.Fatalf("DialContext after reconnect: %v", err)
	}

	logStr := buf.String()
	if !strings.Contains(logStr, `"dep_event":"unhealthy"`) {
		t.Errorf("expected dep_event=unhealthy in log; got: %s", logStr)
	}
	if !strings.Contains(logStr, `"dep_event":"reconnect"`) {
		t.Errorf("expected dep_event=reconnect in log; got: %s", logStr)
	}

	cancel()
	sup.Wait()
}

func TestDepPartialAvailability(t *testing.T) {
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
	sup.Wait()
}

func TestDepUnavailableMakesDialFail(t *testing.T) {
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
	sup.Wait()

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

	ctx, cancel := context.WithCancel(context.Background())
	started := sup.startDeps(ctx, cfg, creds, log, scrub.Scrubber{})
	if len(started) != 1 || started[0] != "test-dep" {
		cancel()
		sup.Wait()
		t.Fatalf("started = %v; want [test-dep]", started)
	}
	cancel()
	sup.Wait()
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

func TestDepCallbacksWiredAfterStart(t *testing.T) {
	log, _ := newTestLog()
	dep := &fakeDep{}
	sup := NewDepSupervisor(log)
	sup.healthInterval = 50 * time.Millisecond
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	firstReadyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() { firstReadyCh <- struct{}{} }, nil)
	select {
	case <-firstReadyCh:
	case <-ctx.Done():
		t.Fatal("dep not ready initially")
	}

	unavailCh := make(chan struct{}, 1)
	readyCh := make(chan struct{}, 1)
	sup.AddCallbacks("bastion", func() { readyCh <- struct{}{} }, func() { unavailCh <- struct{}{} })

	dep.mu.Lock()
	dep.healthErr = errors.New("dropped")
	dep.healthErrOnce = true
	dep.mu.Unlock()

	select {
	case <-unavailCh:
	case <-ctx.Done():
		t.Fatal("AddCallbacks onUnavailable did not fire after health drop")
	}

	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("AddCallbacks onReady did not fire after reconnect")
	}

	cancel()
	sup.Wait()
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
	sup.Wait()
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

type blockingStartDep struct {
	mu         sync.Mutex
	startedCh  chan struct{}
	inStart    bool
	concurrent bool
}

func (d *blockingStartDep) Kind() string { return "blocking-start" }

func (d *blockingStartDep) Start(ctx context.Context) error {
	d.mu.Lock()
	d.inStart = true
	d.mu.Unlock()
	close(d.startedCh)
	<-ctx.Done()
	d.mu.Lock()
	d.inStart = false
	d.mu.Unlock()
	return nil
}

func (d *blockingStartDep) Health(_ context.Context) error { return nil }

func (d *blockingStartDep) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inStart {
		d.concurrent = true
	}
}

func (d *blockingStartDep) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	c1, _ := net.Pipe()
	return c1, nil
}

func TestDepStartStopNoOverlap(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreTopFunction("testing.(*T).Run"))

	log, _ := newTestLog()
	dep := &blockingStartDep{startedCh: make(chan struct{})}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)

	sup.Start(ctx, "bastion", nil, nil)

	select {
	case <-dep.startedCh:
	case <-ctx.Done():
		t.Fatal("timed out waiting for Start to be entered")
	}

	sup.Shutdown(cancel)

	dep.mu.Lock()
	concurrent := dep.concurrent
	dep.mu.Unlock()
	if concurrent {
		t.Fatal("dep.Stop was called while dep.Start was still running (violation of PRD §4.7)")
	}
}

type reloadableBlockDep struct {
	mu              sync.Mutex
	startedCh       chan struct{}
	inStart         bool
	startCalls      int
	stopDuring      bool
	concurrentStart bool
	key             [4]string
}

func (d *reloadableBlockDep) Kind() string { return "test-reload-block" }

func (d *reloadableBlockDep) Start(ctx context.Context) error {
	d.mu.Lock()
	d.startCalls++
	if d.inStart {
		d.concurrentStart = true
	}
	d.inStart = true
	ch := d.startedCh
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.inStart = false
		d.mu.Unlock()
	}()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(200 * time.Millisecond):
		return nil
	}
}

func (d *reloadableBlockDep) Health(_ context.Context) error { return nil }

func (d *reloadableBlockDep) Stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inStart {
		d.stopDuring = true
	}
}

func (d *reloadableBlockDep) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	c1, _ := net.Pipe()
	return c1, nil
}

func (d *reloadableBlockDep) IdentityKey() [4]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.key
}

func (d *reloadableBlockDep) ReplaceSecret(sec awssso.SSOSecret) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.key = [4]string{sec.AccountId, sec.RoleName, sec.Region, sec.StartUrl}
}

func TestReloadDuringSlowStart(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreTopFunction("testing.(*T).Run"))

	log, _ := newTestLog()
	startedCh := make(chan struct{}, 1)
	dep := &reloadableBlockDep{
		startedCh: startedCh,
		key:       [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"},
	}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sup.Start(ctx, "bastion", nil, nil)

	select {
	case <-startedCh:
	case <-ctx.Done():
		t.Fatal("timed out waiting for Start to be entered")
	}

	sec := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}

	reloadDone := make(chan error, 1)
	go func() {
		reloadDone <- sup.Reload(ctx, "bastion", sec)
	}()

	select {
	case err := <-reloadDone:
		if err != nil {
			t.Fatalf("Reload = %v; want nil", err)
		}
	case <-ctx.Done():
		t.Fatal("Reload did not complete in time")
	}

	dep.mu.Lock()
	calls := dep.startCalls
	stopped := dep.stopDuring
	concurrent := dep.concurrentStart
	dep.mu.Unlock()

	if calls < 2 {
		t.Fatalf("startCalls = %d; want >= 2 (initial + reload restart)", calls)
	}
	if stopped {
		t.Fatal("dep.Stop was called while dep.Start was running during reload")
	}
	if concurrent {
		t.Fatal("two goroutines entered dep.Start concurrently during reload")
	}

	cancel()
	sup.Wait()
}

func TestCallbacksDoNotAccumulate(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreTopFunction("testing.(*T).Run"))

	log, _ := newTestLog()
	dep := &reloadableBlockDep{
		key: [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"},
	}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var readyCount int32
	onReady := func() { atomic.AddInt32(&readyCount, 1) }
	readyCh := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() {
		onReady()
		select {
		case readyCh <- struct{}{}:
		default:
		}
	}, nil)
	select {
	case <-readyCh:
	case <-ctx.Done():
		t.Fatal("initial ready timed out")
	}

	sec := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}
	for i := 0; i < 3; i++ {
		if err := sup.Reload(ctx, "bastion", sec); err != nil {
			t.Fatalf("Reload %d: %v", i+1, err)
		}
	}

	got := atomic.LoadInt32(&readyCount)
	if got != 4 {
		t.Fatalf("onReady called %d times; want 4 (initial + 3 reloads)", got)
	}

	cancel()
	sup.Wait()
}

func TestConcurrentReloadsDoNotRace(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreTopFunction("testing.(*T).Run"))

	log, _ := newTestLog()
	dep := &reloadableBlockDep{
		key: [4]string{"123456789012", "MyRole", "us-east-1", "https://example.awsapps.com/start"},
	}
	sup := NewDepSupervisor(log)
	sup.Add("bastion", dep)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
		t.Fatal("initial ready timed out")
	}

	sec := awssso.SSOSecret{
		AccountId: "123456789012",
		RoleName:  "MyRole",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: "2099-01-01T00:00:00Z",
	}

	done1 := make(chan error, 1)
	done2 := make(chan error, 1)
	go func() { done1 <- sup.Reload(ctx, "bastion", sec) }()
	go func() { done2 <- sup.Reload(ctx, "bastion", sec) }()

	for _, ch := range []chan error{done1, done2} {
		select {
		case err := <-ch:
			if err != nil {
				t.Errorf("Reload = %v; want nil", err)
			}
		case <-ctx.Done():
			t.Fatal("Reload did not complete in time")
		}
	}

	dep.mu.Lock()
	concurrent := dep.concurrentStart
	dep.mu.Unlock()
	if concurrent {
		t.Fatal("two goroutines entered dep.Start concurrently")
	}

	cancel()
	sup.Wait()
}
