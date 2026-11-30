package cli

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestDepStatusHostGivesExit2(t *testing.T) {
	std := IO{
		In:   strings.NewReader(""),
		Out:  &strings.Builder{},
		Err:  &strings.Builder{},
		Mode: ModeHost,
	}
	code := Run([]string{"dep", "status"}, std)
	if code != ExitUsage {
		t.Fatalf("Run(dep status) on host = %d; want %d (ExitUsage)", code, ExitUsage)
	}
}

func TestDepStatusConnectsToSocket(t *testing.T) {
	t.Run("ok_true_exits_0", func(t *testing.T) {
		sock := tempSock(t)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()

		type opCapture struct {
			Op string `json:"op"`
		}
		done := make(chan opCapture, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req opCapture
			_ = json.NewDecoder(conn).Decode(&req)
			done <- req
			_ = json.NewEncoder(conn).Encode(map[string]any{
				"ok":           true,
				"dependencies": []any{},
			})
		}()

		old := reloadSocket
		reloadSocket = sock
		t.Cleanup(func() { reloadSocket = old })

		out := &strings.Builder{}
		std := IO{
			In:   strings.NewReader(""),
			Out:  out,
			Err:  &strings.Builder{},
			Mode: ModeContainer,
		}
		code := depStatus(nil, std)
		if code != ExitOK {
			t.Fatalf("exit = %d; want 0", code)
		}
		req := <-done
		if req.Op != "status" {
			t.Errorf("op = %q; want %q", req.Op, "status")
		}
		if !strings.Contains(out.String(), `"ok"`) {
			t.Errorf("output %q does not contain ok field", out.String())
		}
	})

	t.Run("ok_false_exits_1", func(t *testing.T) {
		sock := tempSock(t)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req map[string]any
			_ = json.NewDecoder(conn).Decode(&req)
			_ = json.NewEncoder(conn).Encode(map[string]any{"ok": false, "error": "daemon error"})
		}()

		old := reloadSocket
		reloadSocket = sock
		t.Cleanup(func() { reloadSocket = old })

		std := IO{
			In:   strings.NewReader(""),
			Out:  &strings.Builder{},
			Err:  &strings.Builder{},
			Mode: ModeContainer,
		}
		code := depStatus(nil, std)
		if code != ExitFailure {
			t.Fatalf("exit = %d; want 1", code)
		}
	})

	t.Run("no_socket_exits_1_within_15s", func(t *testing.T) {
		noSock := tempSock(t) + "-absent"
		old := reloadSocket
		reloadSocket = noSock
		t.Cleanup(func() { reloadSocket = old })

		start := time.Now()
		std := IO{
			In:   strings.NewReader(""),
			Out:  &strings.Builder{},
			Err:  &strings.Builder{},
			Mode: ModeContainer,
		}
		code := depStatus(nil, std)
		elapsed := time.Since(start)
		if code != ExitFailure {
			t.Fatalf("exit = %d; want 1", code)
		}
		if elapsed > 15*time.Second {
			t.Fatalf("took %v; want < 15s", elapsed)
		}
	})
}
