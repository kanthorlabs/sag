package ssm_test

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/dep/ssm/ssmfake"
)

type ioResult struct {
	n   int
	err error
}

func pendingRead(conn net.Conn) <-chan ioResult {
	done := make(chan ioResult, 1)
	go func() {
		n, err := conn.Read(make([]byte, 16))
		done <- ioResult{n: n, err: err}
	}()
	return done
}

func expectDeadlineExceeded(t *testing.T, done <-chan ioResult) {
	t.Helper()
	select {
	case r := <-done:
		if !errors.Is(r.err, os.ErrDeadlineExceeded) {
			t.Fatalf("err = %v; want os.ErrDeadlineExceeded", r.err)
		}
		var ne net.Error
		if !errors.As(r.err, &ne) || !ne.Timeout() {
			t.Fatalf("err = %v; want net.Error with Timeout() true", r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending call did not return after the deadline")
	}
}

func TestReadDeadlineInPastStopsPendingRead(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	done := pendingRead(conn)
	time.Sleep(100 * time.Millisecond)
	go func() { _ = conn.SetDeadline(time.Now()) }()

	expectDeadlineExceeded(t, done)
}

func TestReadDeadlineInFutureStopsPendingRead(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	done := pendingRead(conn)
	time.Sleep(100 * time.Millisecond)
	go func() { _ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond)) }()

	expectDeadlineExceeded(t, done)
}

func TestReadDeadlineResetAllowsRead(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	if err := conn.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("SetReadDeadline past: %v", err)
	}
	if _, err := conn.Read(make([]byte, 16)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Read with past deadline: err = %v; want os.ErrDeadlineExceeded", err)
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		t.Fatalf("SetReadDeadline zero: %v", err)
	}

	var id [16]byte
	id[0] = 0xd0
	if err := agent.SendOutputWithID(context.Background(), ssmfake.FirstDataSequenceNumber, 0, id, []byte("after reset")); err != nil {
		t.Fatalf("SendOutputWithID: %v", err)
	}

	select {
	case r := <-pendingRead(conn):
		if r.err != nil || r.n != len("after reset") {
			t.Fatalf("Read after reset: n=%d err=%v", r.n, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Read after deadline reset did not return data")
	}
}

func TestWriteDeadlineStopsWriteWhilePaused(t *testing.T) {
	agent, srvURL := newAgentServer(t, ssmfake.AgentConfig{})
	conn := dialAgent(t, agent, srvURL)
	if !agent.WaitForConn(2 * time.Second) {
		t.Fatal("agent did not get connection")
	}

	_ = agent.SendPause(context.Background())
	time.Sleep(100 * time.Millisecond)

	done := make(chan ioResult, 1)
	go func() {
		n, err := conn.Write([]byte("blocked by pause"))
		done <- ioResult{n: n, err: err}
	}()
	time.Sleep(100 * time.Millisecond)
	go func() { _ = conn.SetWriteDeadline(time.Now()) }()

	expectDeadlineExceeded(t, done)
}
