package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/kanthorlabs/sag/internal/adapter/postgres"
)

func configFixture(name string) string {
	return filepath.Join("..", "config", "testdata", name+".yaml")
}

func setConfigCheckPaths(t *testing.T, p Paths) {
	t.Helper()
	saved := paths
	paths = p
	t.Cleanup(func() { paths = saved })
}

func runConfigCheck(args ...string) (int, string, string) {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	std := IO{In: strings.NewReader(""), Out: out, Err: errOut, IsTerminal: func(any) bool { return false }, Mode: ModeContainer}
	code := Run(append([]string{"config", "check"}, args...), std)
	return code, out.String(), errOut.String()
}

func TestConfigCheckRejects(t *testing.T) {
	setConfigCheckPaths(t, Paths{Config: configFixture("valid"), Secrets: filepath.Join(t.TempDir(), "absent"), SecretUID: os.Getuid()})
	for _, name := range []string{"inline-dsn", "unknown-key", "max-rows-over-limit", "recheck-interval-5s"} {
		t.Run(name, func(t *testing.T) {
			code, out, errOut := runConfigCheck("--config", configFixture(name))
			if code != ExitFailure {
				t.Fatalf("exit = %d; want %d; stderr %q", code, ExitFailure, errOut)
			}
			if strings.Contains(out+errOut, "postgres://") || strings.Contains(out+errOut, "p4ss") {
				t.Fatal("output holds the inline DSN")
			}
		})
	}
}

func TestConfigValidWithoutSecretsDir(t *testing.T) {
	setConfigCheckPaths(t, Paths{Config: configFixture("valid"), Secrets: filepath.Join(t.TempDir(), "absent"), SecretUID: os.Getuid()})
	if code, _, errOut := runConfigCheck("--config", configFixture("valid")); code != ExitOK {
		t.Fatalf("exit = %d; want %d; stderr %q", code, ExitOK, errOut)
	}
	if code, _, errOut := runConfigCheck(); code != ExitOK {
		t.Fatalf("default path: exit = %d; want %d; stderr %q", code, ExitOK, errOut)
	}
}

func TestConfigCheckSecretsDirMissingSecret(t *testing.T) {
	setConfigCheckPaths(t, Paths{Secrets: t.TempDir(), SecretUID: os.Getuid()})
	if code, _, _ := runConfigCheck("--config", configFixture("valid")); code != ExitFailure {
		t.Fatalf("exit = %d; want %d", code, ExitFailure)
	}
}

func TestConfigCheckMasterKey(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"sag-tls-cert", "sag-tls-key", "sag-orders", "sag-partner-ledger"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o400); err != nil {
			t.Fatal(err)
		}
	}
	setConfigCheckPaths(t, Paths{Secrets: dir, SecretUID: os.Getuid()})
	code, _, errOut := runConfigCheck("--config", configFixture("valid"))
	if code != ExitFailure || !strings.Contains(errOut, "sag-master-key") {
		t.Fatalf("absent master key: exit = %d, stderr %q; want %d and the secret name", code, errOut, ExitFailure)
	}
	key := filepath.Join(dir, "sag-master-key")
	if err := os.WriteFile(key, []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runConfigCheck("--config", configFixture("valid"))
	if code != ExitFailure || !strings.Contains(errOut, "want -r--------") {
		t.Fatalf("master key mode 0444: exit = %d, stderr %q; want %d and the mode", code, errOut, ExitFailure)
	}
	if err := os.Chmod(key, 0o400); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runConfigCheck("--config", configFixture("valid"))
	if code != ExitOK || !strings.Contains(out, "config ok") {
		t.Fatalf("all secrets valid: exit = %d, stdout %q, stderr %q; want %d and config ok", code, out, errOut, ExitOK)
	}
}

func TestConfigCheckUnknownKind(t *testing.T) {
	data, err := os.ReadFile(configFixture("valid"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sag.yaml")
	if err := os.WriteFile(path, bytes.Replace(data, []byte("kind: postgres"), []byte("kind: mysql"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	setConfigCheckPaths(t, Paths{Secrets: filepath.Join(t.TempDir(), "absent"), SecretUID: os.Getuid()})
	code, _, errOut := runConfigCheck("--config", path)
	if code != ExitFailure || !strings.Contains(errOut, "mysql") {
		t.Fatalf("exit = %d, stderr %q; want %d and the kind", code, errOut, ExitFailure)
	}
}

func TestConfigCheckUsage(t *testing.T) {
	for _, args := range [][]string{{"extra"}, {"--config"}, {"--nope"}} {
		if code, _, _ := runConfigCheck(args...); code != ExitUsage {
			t.Fatalf("args %q: exit = %d; want %d", args, code, ExitUsage)
		}
	}
}

func TestConfigCheckHostUsesResolvedPath(t *testing.T) {
	resolvedPath := configFixture("valid")
	var resolvedCalled bool

	old := resolveHostConfigPathFn
	resolveHostConfigPathFn = func() (string, error) {
		resolvedCalled = true
		return resolvedPath, nil
	}
	t.Cleanup(func() { resolveHostConfigPathFn = old })

	setConfigCheckPaths(t, Paths{
		Config:    configFixture("unknown-key"),
		Secrets:   filepath.Join(t.TempDir(), "absent"),
		SecretUID: os.Getuid(),
	})

	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	std := IO{In: strings.NewReader(""), Out: out, Err: errOut, IsTerminal: func(any) bool { return false }, Mode: ModeHost}
	code := Run([]string{"config", "check"}, std)

	if !resolvedCalled {
		t.Error("resolveHostConfigPathFn was not called in host mode")
	}
	if code != ExitOK {
		t.Fatalf("config check on host = %d; want ExitOK; stderr: %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "config ok") {
		t.Errorf("stdout = %q; want 'config ok'", out.String())
	}
}

func TestAWSRefSkipsFileCheck(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"sag-tls-cert", "sag-tls-key", "sag-master-key", "sag-aws-credentials", "sag-local-db"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o400); err != nil {
			t.Fatal(err)
		}
	}
	setConfigCheckPaths(t, Paths{Secrets: dir, SecretUID: os.Getuid()})
	code, out, errOut := runConfigCheck("--config", configFixture("d82-aws-ref"))
	if code != ExitOK || !strings.Contains(out, "config ok") {
		t.Fatalf("exit = %d, stdout %q, stderr %q; want 0 and config ok", code, out, errOut)
	}
}
