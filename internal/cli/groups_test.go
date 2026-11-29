package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
)

func makeGroupStdErr() (IO, *bytes.Buffer) {
	errBuf := &bytes.Buffer{}
	return IO{
		In:         strings.NewReader(""),
		Out:        io.Discard,
		Err:        errBuf,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}, errBuf
}

func TestSGAC12_CreateGroupValidation(t *testing.T) {
	t.Run("group_and_backend_exit2", func(t *testing.T) {
		std, errBuf := makeGroupStdErr()
		code := credentialCreate([]string{"orders", "--kind", "fakedb", "--group", "personal", "--backend", "podman"}, std)
		if code != ExitUsage {
			t.Errorf("got exit %d; want %d (ExitUsage)", code, ExitUsage)
		}
		if !strings.Contains(errBuf.String(), "--group and --backend are mutually exclusive") {
			t.Errorf("stderr %q; want '--group and --backend are mutually exclusive'", errBuf.String())
		}
	})

	t.Run("unknown_group_exit1", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "sag.yaml"), []byte(`version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
`), 0o644); err != nil {
			t.Fatal(err)
		}
		old := buildCfgFn
		buildCfgFn = func() (service.Config, func(), error) {
			return service.Config{Podman: podman.Runner{Path: "/dev/null"}, CfgDir: dir}, func() {}, nil
		}
		t.Cleanup(func() { buildCfgFn = old })

		std, errBuf := makeGroupStdErr()
		code := credentialCreate([]string{"orders", "--kind", "postgres", "--group", "personal"}, std)
		if code != ExitFailure {
			t.Errorf("unknown group: got exit %d; want %d (ExitFailure)", code, ExitFailure)
		}
		if !strings.Contains(errBuf.String(), "not found in storage.groups") {
			t.Errorf("stderr %q; want 'not found in storage.groups'", errBuf.String())
		}
	})

	t.Run("readonly_without_existing_key_exit1", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "sag.yaml"), []byte(`version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  groups:
    shared:
      backend: podman
      item: sag-group-shared
      writable: false
`), 0o644); err != nil {
			t.Fatal(err)
		}
		old := buildCfgFn
		buildCfgFn = func() (service.Config, func(), error) {
			return service.Config{Podman: podman.Runner{Path: "/dev/null"}, CfgDir: dir}, func() {}, nil
		}
		t.Cleanup(func() { buildCfgFn = old })

		std, errBuf := makeGroupStdErr()
		code := credentialCreate([]string{"orders", "--kind", "postgres", "--group", "shared"}, std)
		if code != ExitFailure {
			t.Errorf("ro without existing-key: got exit %d; want %d", code, ExitFailure)
		}
		if !strings.Contains(errBuf.String(), "is read-only; use --existing-key") {
			t.Errorf("stderr %q; want 'is read-only; use --existing-key'", errBuf.String())
		}
	})

	t.Run("existing_key_on_writable_exit1", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "sag.yaml"), []byte(`version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  groups:
    personal:
      backend: podman
      item: sag-group-personal
      writable: true
`), 0o644); err != nil {
			t.Fatal(err)
		}
		old := buildCfgFn
		buildCfgFn = func() (service.Config, func(), error) {
			return service.Config{Podman: podman.Runner{Path: "/dev/null"}, CfgDir: dir}, func() {}, nil
		}
		t.Cleanup(func() { buildCfgFn = old })

		std, errBuf := makeGroupStdErr()
		code := credentialCreate([]string{"orders", "--kind", "postgres", "--group", "personal", "--existing-key", "orders.conn"}, std)
		if code != ExitFailure {
			t.Errorf("existing-key on writable: got exit %d; want %d", code, ExitFailure)
		}
		if !strings.Contains(errBuf.String(), "--existing-key needs a read-only group") {
			t.Errorf("stderr %q; want '--existing-key needs a read-only group'", errBuf.String())
		}
	})
}

func TestSGAC13_DefaultGroupRouting(t *testing.T) {
	t.Run("no_group_no_backend_sets_BackendExplicit_false", func(t *testing.T) {
		opts, ok := parseCredentialCreateFlags([]string{"orders", "--kind", "postgres"}, hostStd())
		if !ok {
			t.Fatal("parseCredentialCreateFlags returned false")
		}
		if opts.BackendExplicit {
			t.Error("BackendExplicit = true; want false when --backend not set")
		}
		if opts.Group != "" {
			t.Errorf("Group = %q; want empty when --group not set", opts.Group)
		}
	})

	t.Run("explicit_backend_sets_BackendExplicit_true", func(t *testing.T) {
		opts, ok := parseCredentialCreateFlags([]string{"orders", "--kind", "postgres", "--backend", "podman"}, hostStd())
		if !ok {
			t.Fatal("parseCredentialCreateFlags returned false")
		}
		if !opts.BackendExplicit {
			t.Error("BackendExplicit = false; want true when --backend podman is set")
		}
	})
}
