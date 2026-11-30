package cli

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tempSock(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sag")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "r.sock")
}

func TestDepReloadHostGivesExit2(t *testing.T) {
	std := IO{
		In:   strings.NewReader("{}"),
		Out:  &strings.Builder{},
		Err:  &strings.Builder{},
		Mode: ModeHost,
	}
	code := Run([]string{"dep", "reload", "dep-name"}, std)
	if code != ExitUsage {
		t.Fatalf("Run(dep reload) on host = %d; want %d (ExitUsage)", code, ExitUsage)
	}
}

func TestDepReloadConnectsToSocket(t *testing.T) {
	const depName = "my-dep"
	secret := map[string]string{
		"accessToken": "tok",
		"accountId":   "123456789012",
		"roleName":    "MyRole",
		"region":      "us-east-1",
		"startUrl":    "https://example.awsapps.com/start",
		"expiresAt":   time.Now().Add(8 * time.Hour).Format(time.RFC3339),
	}
	secretJSON, _ := json.Marshal(secret)
	encoded := base64.StdEncoding.EncodeToString(secretJSON)

	type requestCapture struct {
		Dep    string `json:"dep"`
		Secret string `json:"secret"`
	}

	t.Run("ok_true_exits_0", func(t *testing.T) {
		sock := tempSock(t)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()

		done := make(chan requestCapture, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req requestCapture
			_ = json.NewDecoder(conn).Decode(&req)
			done <- req
			_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true})
		}()

		old := reloadSocket
		reloadSocket = sock
		t.Cleanup(func() { reloadSocket = old })

		std := IO{
			In:   strings.NewReader(string(secretJSON)),
			Out:  &strings.Builder{},
			Err:  &strings.Builder{},
			Mode: ModeContainer,
		}
		code := depReload([]string{depName}, std)
		if code != ExitOK {
			t.Fatalf("exit = %d; want 0", code)
		}
		req := <-done
		if req.Dep != depName {
			t.Errorf("request dep = %q; want %q", req.Dep, depName)
		}
		if req.Secret != encoded {
			t.Errorf("request secret = %q; want base64-encoded secret", req.Secret)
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
			_ = json.NewEncoder(conn).Encode(map[string]any{"ok": false, "error": "token invalid"})
		}()

		old := reloadSocket
		reloadSocket = sock
		t.Cleanup(func() { reloadSocket = old })

		std := IO{
			In:   strings.NewReader(string(secretJSON)),
			Out:  &strings.Builder{},
			Err:  &strings.Builder{},
			Mode: ModeContainer,
		}
		code := depReload([]string{depName}, std)
		if code != ExitFailure {
			t.Fatalf("exit = %d; want 1", code)
		}
	})

	t.Run("no_socket_exits_1_within_10s", func(t *testing.T) {
		noSock := tempSock(t) + "-absent"
		old := reloadSocket
		reloadSocket = noSock
		t.Cleanup(func() { reloadSocket = old })

		start := time.Now()
		std := IO{
			In:   strings.NewReader(string(secretJSON)),
			Out:  &strings.Builder{},
			Err:  &strings.Builder{},
			Mode: ModeContainer,
		}
		code := depReload([]string{depName}, std)
		elapsed := time.Since(start)
		if code != ExitFailure {
			t.Fatalf("exit = %d; want 1", code)
		}
		if elapsed > 11*time.Second {
			t.Fatalf("took %v; want < 11s", elapsed)
		}
	})
}
