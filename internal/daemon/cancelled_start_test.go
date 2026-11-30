package daemon

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/depstatus"
)

type startBlocksUntilCancelDep struct {
	started chan struct{}
}

func (d *startBlocksUntilCancelDep) Kind() string { return "daemon-start-blocks-dep" }

func (d *startBlocksUntilCancelDep) Start(ctx context.Context) error {
	close(d.started)
	<-ctx.Done()
	return ctx.Err()
}

func (d *startBlocksUntilCancelDep) Health(context.Context) error { return nil }

func (d *startBlocksUntilCancelDep) Stop() {}

func (d *startBlocksUntilCancelDep) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, net.ErrClosed
}

func TestCancelledStartKeepsLoginRequired(t *testing.T) {
	log, buf := newTestLog()
	sup := NewDepSupervisor(log)
	dep := &startBlocksUntilCancelDep{started: make(chan struct{})}
	sup.Add("bastion", dep)
	e := sup.entries["bastion"]

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sup.launchLifecycle(ctx, e)

	select {
	case <-dep.started:
	case <-time.After(2 * time.Second):
		t.Fatal("dependency Start was not called")
	}

	e.mu.Lock()
	lifecycleCancel := e.lifecycleCancel
	done := e.lifecycleDone
	e.mu.Unlock()
	e.transition(depStateLoginRequired, depstatus.ErrorSessionEnded)
	lifecycleCancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("lifecycle did not end after cancel")
	}

	e.mu.Lock()
	state := e.state
	e.mu.Unlock()
	if state != depStateLoginRequired {
		t.Fatalf("state = %v; want login_required", state)
	}
	if strings.Contains(buf.String(), "dependency start failed") {
		t.Fatal("a cancelled start logs dependency start failed")
	}
}
