package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
	"github.com/kanthorlabs/sag/internal/stepline"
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

func TestCreateGroupValidation(t *testing.T) {
	t.Run("group_and_backend_exit2", func(t *testing.T) {
		std, errBuf := makeGroupStdErr()
		code := callCredentialCreate([]string{"orders", "--kind", "fakedb", "--group", "personal", "--backend", "podman"}, std)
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
		code := callCredentialCreate([]string{"orders", "--kind", "postgres", "--group", "personal"}, std)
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
		code := callCredentialCreate([]string{"orders", "--kind", "postgres", "--group", "shared"}, std)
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
		code := callCredentialCreate([]string{"orders", "--kind", "postgres", "--group", "personal", "--existing-key", "orders.conn"}, std)
		if code != ExitFailure {
			t.Errorf("existing-key on writable: got exit %d; want %d", code, ExitFailure)
		}
		if !strings.Contains(errBuf.String(), "--existing-key needs a read-only group") {
			t.Errorf("stderr %q; want '--existing-key needs a read-only group'", errBuf.String())
		}
	})
}

func TestDefaultGroupRouting(t *testing.T) {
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

const fakePodmanGroupDeleteScript = `#!/bin/sh
d="$SAG_FAKE_PODMAN_LOG"
n=$(ls "$d" | grep -c '\.args$')
printf '%s\n' "$@" > "$d/$n.args"
env > "$d/$n.env"
case "$1 $2 $3" in
"secret inspect --showsecret")
  ITEM="$4"
  cat << SJSON
[{"Spec":{"Name":"$ITEM","Labels":{"sag.group":"personal"}},"SecretData":"{\"grptest.conn\":\"v\",\"other.conn\":\"v\"}","UpdatedAt":"2024-01-01T00:00:00Z"}]
SJSON
  cat > "$d/$n.stdin"
  ;;
*)
  cat > "$d/$n.stdin"
  case "$1 $2" in
  "container inspect") printf 'false\n' ;;
  "secret ls") printf '' ;;
  "secret inspect")
    ITEM="$3"
    printf '[{"ID":"a","Spec":{"Name":"%s","Labels":{"sag.group":"personal"}},"CreatedAt":"2024-01-01T00:00:00Z","UpdatedAt":"2024-01-01T00:00:00Z"}]\n' "$ITEM"
    ;;
  "run --rm") exit 0 ;;
  "secret rm") exit 0 ;;
  esac
  ;;
esac
exit 0
`

const groupDeleteSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  groups:
    personal:
      backend: podman
      item: sag-test-sg-personal
      writable: true
resources:
  grptest:
    kind: fakedb
    connection: secret:sag-test-sg-personal#grptest.conn
    agents: [agent-a]
`

func TestDeleteGroupStorageWired(t *testing.T) {
	binDir, logDir, cfgDir := t.TempDir(), t.TempDir(), t.TempDir()
	fake := filepath.Join(binDir, "podman")
	if err := os.WriteFile(fake, []byte(fakePodmanGroupDeleteScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(groupDeleteSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAG_FAKE_PODMAN_LOG", logDir)

	withDeleteFakeTTY(t, "grptest")
	withFakeCfg(t, service.Config{
		Podman: podman.Runner{Path: fake},
		CfgDir: cfgDir,
	})
	oldStart := startFn
	startFn = func(_ context.Context, _ service.Config, _ stepline.Writer) error { return nil }
	t.Cleanup(func() { startFn = oldStart })

	std := IO{Out: io.Discard, Err: &bytes.Buffer{}}
	code := callCredentialDelete([]string{"grptest"}, std)
	if code != ExitOK {
		t.Fatalf("credentialDelete = %d; want ExitOK; stderr: %s",
			code, std.Err.(*bytes.Buffer).String())
	}

	calls := readDeleteCalls(t, logDir)
	create, ok := findCallByVerb(calls, "secret", "create")
	if !ok {
		t.Fatal("no secret create call found; RemoveKey was not called")
	}
	createArgs := callArgs(create)
	hasReplace := false
	for _, a := range createArgs {
		if a == "--replace" {
			hasReplace = true
		}
	}
	if !hasReplace {
		t.Errorf("secret create call missing --replace: %v", createArgs)
	}

	var written map[string]string
	if err := json.Unmarshal([]byte(create.stdin), &written); err != nil {
		t.Fatalf("secret create stdin is not valid JSON: %v; raw: %q", err, create.stdin)
	}
	if _, ok := written["grptest.conn"]; ok {
		t.Error("grptest.conn still in group item JSON after delete; RemoveKey had no effect")
	}
	if _, ok := written["other.conn"]; !ok {
		t.Error("other.conn was removed from group item JSON")
	}
}
