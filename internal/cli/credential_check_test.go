package cli

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const checkTestValue = "postgres://reader:fake-check-pw@db.example.com:5432/appdb"

func checkIO() (IO, *strings.Builder, *strings.Builder) {
	out := &strings.Builder{}
	errOut := &strings.Builder{}
	return IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        errOut,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeContainer,
	}, out, errOut
}

func fakeCheckSocket(t *testing.T, answer checkSocketResponse) <-chan checkSocketRequest {
	t.Helper()
	dir, err := os.MkdirTemp("", "sag-chk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "r.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	old := reloadSocket
	reloadSocket = sock
	t.Cleanup(func() { reloadSocket = old })
	got := make(chan checkSocketRequest, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req checkSocketRequest
		if err := json.NewDecoder(conn).Decode(&req); err != nil {
			return
		}
		got <- req
		_ = json.NewEncoder(conn).Encode(answer)
	}()
	return got
}

func TestCredentialCheckSendsCheckOperation(t *testing.T) {
	got := fakeCheckSocket(t, checkSocketResponse{OK: true})
	std, _, _ := checkIO()
	std.In = strings.NewReader(`{"value":"` + checkTestValue + `","tls_ca":"-----BEGIN CERTIFICATE-----\nAA==\n-----END CERTIFICATE-----\n"}`)

	code := credentialCheck([]string{"--kind", "postgres", "--tls", "verify-full", "--via", "bastion", "--name", "orders"}, std)
	if code != ExitOK {
		t.Fatalf("exit %d; want %d", code, ExitOK)
	}
	req := <-got
	if req.Op != "check" {
		t.Fatalf("op = %q; want check", req.Op)
	}
	c := req.Check
	if c.Kind != "postgres" || c.TLS != "verify-full" || c.Via != "bastion" || c.Name != "orders" || c.Value != checkTestValue || !strings.Contains(c.TLSCA, "BEGIN CERTIFICATE") {
		t.Fatalf("check body has wrong fields: kind=%q tls=%q via=%q name=%q value-match=%v ca=%v", c.Kind, c.TLS, c.Via, c.Name, c.Value == checkTestValue, c.TLSCA != "")
	}
}

func TestCredentialCheckPrintsDaemonError(t *testing.T) {
	fakeCheckSocket(t, checkSocketResponse{Error: "credential check: authentication failed for user \"reader\" (SQLSTATE 28P01)", Stage: "authentication"})
	std, _, errOut := checkIO()
	std.In = strings.NewReader(`{"value":"` + checkTestValue + `","tls_ca":null}`)

	code := credentialCheck([]string{"--kind", "postgres", "--tls", "disable"}, std)
	if code != ExitFailure {
		t.Fatalf("exit %d; want %d", code, ExitFailure)
	}
	if errOut.String() != "sag: credential check: authentication failed for user \"reader\" (SQLSTATE 28P01)\n" {
		t.Fatalf("stderr = %q; want the daemon error once", errOut.String())
	}
}

func TestCredentialCheckWithoutDaemonFails(t *testing.T) {
	old := reloadSocket
	reloadSocket = filepath.Join(t.TempDir(), "absent.sock")
	t.Cleanup(func() { reloadSocket = old })
	std, _, errOut := checkIO()
	std.In = strings.NewReader(`{"value":"` + checkTestValue + `","tls_ca":null}`)

	code := credentialCheck([]string{"--kind", "postgres", "--tls", "disable"}, std)
	if code != ExitFailure {
		t.Fatalf("exit %d; want %d", code, ExitFailure)
	}
	if !strings.Contains(errOut.String(), "daemon socket") || strings.Contains(errOut.String(), "fake-check-pw") {
		t.Fatalf("stderr = %q; want a daemon socket error without the value", errOut.String())
	}
}

func TestFixedErrorExit1(t *testing.T) {
	marker := "MARKER_SECRET_VALUE"
	std, _, errOut := checkIO()
	std.In = strings.NewReader(`{"value":"` + marker + `", broken json here`)

	code := credentialCheck([]string{"--kind", "postgres", "--tls", "disable"}, std)
	if code != ExitFailure {
		t.Fatalf("credentialCheck exit %d; want %d", code, ExitFailure)
	}
	if strings.Contains(errOut.String(), marker) {
		t.Errorf("stderr = %q; contains marker %q", errOut.String(), marker)
	}
}

func TestMissingFlagsExit2(t *testing.T) {
	for _, args := range [][]string{{"--tls", "disable"}, {"--kind", "postgres"}, {}} {
		std, _, _ := checkIO()
		if code := credentialCheck(args, std); code != ExitUsage {
			t.Errorf("credentialCheck(%v) exit %d; want %d", args, code, ExitUsage)
		}
	}
}
