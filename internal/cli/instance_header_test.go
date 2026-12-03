package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const instanceHeaderBaseYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`

func writeInstanceConfigDir(t *testing.T, yaml string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sag.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAG_CONFIG_DIR", dir)
	return dir
}

func TestInstanceHeaderForNonDefaultInstance(t *testing.T) {
	dir := writeInstanceConfigDir(t, instanceHeaderBaseYAML+"instance:\n  name: sag-e2e\n  port: 18443\n")
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	printInstanceHeader(IO{Out: out, Err: errOut})
	want := "instance sag-e2e (" + dir + ")\n"
	if errOut.String() != want {
		t.Fatalf("header on stderr = %q; want %q", errOut.String(), want)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout not empty: %q", out.String())
	}
}

func TestInstanceHeaderAbsentForDefaultInstance(t *testing.T) {
	writeInstanceConfigDir(t, instanceHeaderBaseYAML)
	out := &bytes.Buffer{}
	printInstanceHeader(IO{Out: out})
	if out.Len() != 0 {
		t.Fatalf("header = %q; want no output", out.String())
	}
}

func TestHostFormRefusesInvalidConfig(t *testing.T) {
	writeInstanceConfigDir(t, instanceHeaderBaseYAML+"instance:\n  name: Not_Valid\n")
	podmanCalled := false
	saved := loadHostPodmanPath
	t.Cleanup(func() { loadHostPodmanPath = saved })
	loadHostPodmanPath = func() (string, error) {
		podmanCalled = true
		return "/nonexistent/podman", nil
	}
	std, errOut := hostIO()
	code := hostResourceTest([]string{"--all"}, std)
	if code != ExitFailure {
		t.Fatalf("hostResourceTest with invalid sag.yaml = %d; want %d (stderr %q)", code, ExitFailure, errOut.String())
	}
	if !podmanCalled {
		t.Fatal("podman path loader not reached; the test does not cover the instance load")
	}
	if !strings.Contains(errOut.String(), "instance.name") {
		t.Fatalf("stderr = %q; want the sag.yaml error for instance.name", errOut.String())
	}
}

func TestLoadHostInstanceDefaultWithoutConfigFile(t *testing.T) {
	t.Setenv("SAG_CONFIG_DIR", t.TempDir())
	inst, err := loadHostInstance()
	if err != nil {
		t.Fatalf("loadHostInstance without sag.yaml: %v", err)
	}
	if !inst.IsDefault() {
		t.Fatalf("instance = %q; want the default", inst.Name)
	}
}
