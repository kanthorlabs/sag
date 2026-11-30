package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
)

const checkOpPassword = "fake-op-pw-91c2"

const checkOpValue = "postgres://reader:" + checkOpPassword + "@db.example.com:5432/appdb"

type checkOpServer struct {
	sock string
	log  *strings.Builder
	dep  *fakeDep
}

func startCheckOpServer(t *testing.T, depStartErr error) checkOpServer {
	t.Helper()
	log, buf := newTestLog()
	sup := NewDepSupervisor(log)
	dep := &fakeDep{startErr: depStartErr}
	sup.Add("bastion", dep)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ready := make(chan struct{}, 1)
	sup.Start(ctx, "bastion", func() {
		select {
		case ready <- struct{}{}:
		default:
		}
	}, nil)
	if depStartErr == nil {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("fake dependency not ready")
		}
	}
	sock := tempReloadSock(t)
	srv := NewReloadServer(sock, -1, sup, scrub.New(nil))
	go func() { _ = srv.Run(ctx) }()
	waitForSocket(t, sock)
	return checkOpServer{sock: sock, log: buf, dep: dep}
}

func sendCheckOp(t *testing.T, sock string, req checkRequest) socketResponse {
	t.Helper()
	payload, err := json.Marshal(socketRequest{Op: "check", Check: &req})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		t.Fatal(err)
	}
	var resp socketResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func replaceCredentialCheck(t *testing.T, fn func(context.Context, core.ResourceConfig, secret.Credential) error) {
	t.Helper()
	prev := runCredentialCheck
	runCredentialCheck = fn
	t.Cleanup(func() { runCredentialCheck = prev })
}

func requireNoPassword(t *testing.T, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(text, checkOpPassword) {
			t.Fatal("password appears in the response or the log")
		}
	}
}

func TestDXAC55_CredentialCheckInDaemon(t *testing.T) {
	t.Run("failure returns stage and detail and logs it", func(t *testing.T) {
		srv := startCheckOpServer(t, nil)
		replaceCredentialCheck(t, func(context.Context, core.ResourceConfig, secret.Credential) error {
			return &core.CheckFailure{Stage: core.CheckStageAuthentication, SQLState: "28P01", Detail: `authentication failed for user "reader" (SQLSTATE 28P01) ` + checkOpPassword}
		})
		resp := sendCheckOp(t, srv.sock, checkRequest{Name: "orders", Kind: "postgres", TLS: "verify-full", Value: checkOpValue})
		if resp.OK || resp.Stage != core.CheckStageAuthentication || !strings.Contains(resp.Error, `authentication failed for user "reader"`) {
			t.Fatalf("response ok=%v stage=%q error=%q; want an authentication failure", resp.OK, resp.Stage, resp.Error)
		}
		logText := srv.log.String()
		for _, want := range []string{`"msg":"credential check failed"`, `"resource":"orders"`, `"stage":"authentication"`, `"sqlstate":"28P01"`, "authentication failed"} {
			if !strings.Contains(logText, want) {
				t.Fatalf("log lacks %q", want)
			}
		}
		requireNoPassword(t, resp.Error, logText)
	})

	t.Run("via a ready dependency dials through it", func(t *testing.T) {
		srv := startCheckOpServer(t, nil)
		srv.dep.mu.Lock()
		srv.dep.dialErr = errors.New("tunnel refused")
		srv.dep.mu.Unlock()
		replaceCredentialCheck(t, func(ctx context.Context, cfg core.ResourceConfig, _ secret.Credential) error {
			if cfg.Dial == nil {
				return errors.New("no dial function")
			}
			_, err := cfg.Dial(ctx, "tcp", "db.example.com:5432")
			return &core.CheckFailure{Stage: core.CheckStageDial, Detail: "dial db.example.com:5432: " + err.Error()}
		})
		resp := sendCheckOp(t, srv.sock, checkRequest{Name: "orders", Kind: "postgres", TLS: "verify-full", Value: checkOpValue, Via: "bastion"})
		if resp.Stage != core.CheckStageDial || !strings.Contains(resp.Error, "tunnel refused") {
			t.Fatalf("response stage=%q error=%q; want the dependency dial cause", resp.Stage, resp.Error)
		}
		if !strings.Contains(srv.log.String(), `"via":"bastion"`) {
			t.Fatal("log lacks the dependency name")
		}
	})

	t.Run("unknown dependency", func(t *testing.T) {
		srv := startCheckOpServer(t, nil)
		replaceCredentialCheck(t, func(context.Context, core.ResourceConfig, secret.Credential) error { return nil })
		resp := sendCheckOp(t, srv.sock, checkRequest{Kind: "postgres", TLS: "disable", Value: checkOpValue, Via: "absent"})
		if resp.OK || resp.Stage != core.CheckStageDependency || !strings.Contains(resp.Error, "dependency absent is not running in SAG") {
			t.Fatalf("response ok=%v stage=%q error=%q; want a dependency failure", resp.OK, resp.Stage, resp.Error)
		}
	})

	t.Run("dependency not ready", func(t *testing.T) {
		srv := startCheckOpServer(t, errors.New("ssm start refused"))
		replaceCredentialCheck(t, func(context.Context, core.ResourceConfig, secret.Credential) error { return nil })
		resp := sendCheckOp(t, srv.sock, checkRequest{Kind: "postgres", TLS: "disable", Value: checkOpValue, Via: "bastion"})
		if resp.OK || resp.Stage != core.CheckStageDependency || !strings.Contains(resp.Error, "dependency bastion is") {
			t.Fatalf("response ok=%v stage=%q error=%q; want a dependency state failure", resp.OK, resp.Stage, resp.Error)
		}
	})

	t.Run("success logs a pass line", func(t *testing.T) {
		srv := startCheckOpServer(t, nil)
		replaceCredentialCheck(t, func(context.Context, core.ResourceConfig, secret.Credential) error { return nil })
		resp := sendCheckOp(t, srv.sock, checkRequest{Name: "orders", Kind: "postgres", TLS: "verify-full", Value: checkOpValue})
		if !resp.OK || resp.Error != "" {
			t.Fatalf("response ok=%v error=%q; want ok", resp.OK, resp.Error)
		}
		if !strings.Contains(srv.log.String(), `"msg":"credential check passed"`) {
			t.Fatal("log lacks the pass line")
		}
		requireNoPassword(t, srv.log.String())
	})
}
