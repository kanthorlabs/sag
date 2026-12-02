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
	"time"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
)

const depListSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  bastion:
    kind: aws-ssm
    target: i-0123456789abcdef0
    region: eu-west-1
    profile: myprof
resources:
  db:
    kind: postgres
    connection: secret:sag-res-db.conn
    tls: disable
    via:
      - bastion
    agents:
      - claude-code
`

func setupDepListTest(t *testing.T) (cfgDir string, cleanup func()) {
	t.Helper()
	cfgDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(depListSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	oldFetchFn := fetchDepStatesFn
	fetchDepStatesFn = func(_ context.Context, _ podman.Runner, _ io.Writer, _ instance.Names) map[string]string {
		return map[string]string{"bastion": "ready"}
	}
	oldListDeps := runListDeps
	oldList := runCredentialList
	return cfgDir, func() {
		fetchDepStatesFn = oldFetchFn
		runListDeps = oldListDeps
		runCredentialList = oldList
	}
}

func newDepListIO() (IO, *bytes.Buffer, *bytes.Buffer) {
	outBuf := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	return IO{
		In:         strings.NewReader(""),
		Out:        outBuf,
		Err:        errBuf,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}, outBuf, errBuf
}

func TestCredentialListDepsSection(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeList(t, []credential.Entry{
		{Name: "db", Kind: "postgres", TLS: "disable", Agents: []string{"claude-code"}},
	}, nil)

	std, out, _ := newDepListIO()
	code := callCredentialList(nil, std)
	if code != ExitOK {
		t.Fatalf("credentialList = %d; want %d", code, ExitOK)
	}
	text := out.String()
	if !strings.Contains(text, "dependencies") {
		t.Errorf("output missing 'dependencies' section:\n%s", text)
	}
	if !strings.Contains(text, "bastion") {
		t.Errorf("output missing dep name 'bastion':\n%s", text)
	}
	if !strings.Contains(text, "ready") {
		t.Errorf("output missing dep state 'ready':\n%s", text)
	}
}

func TestCredentialListNoCredsNoDeps(t *testing.T) {
	cfgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(`version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
`), 0o644); err != nil {
		t.Fatal(err)
	}
	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeList(t, nil, nil)

	std, out, _ := newDepListIO()
	code := callCredentialList(nil, std)
	if code != ExitOK {
		t.Fatalf("credentialList = %d; want %d", code, ExitOK)
	}
	if !strings.Contains(out.String(), "no credentials") {
		t.Errorf("expected 'no credentials', got: %s", out.String())
	}
}

func TestCredentialListNoCreditHasDeps(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeList(t, nil, nil)

	std, out, _ := newDepListIO()
	code := callCredentialList(nil, std)
	if code != ExitOK {
		t.Fatalf("credentialList = %d; want %d", code, ExitOK)
	}
	text := out.String()
	if strings.Contains(text, "no credentials") {
		t.Errorf("should not print 'no credentials' when deps exist:\n%s", text)
	}
	if !strings.Contains(text, "dependencies") {
		t.Errorf("missing 'dependencies' section:\n%s", text)
	}
}

func TestCredentialListDepsStateUnknownWhenDaemonUnreachable(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	fetchDepStatesFn = func(_ context.Context, _ podman.Runner, stderr io.Writer, _ instance.Names) map[string]string {
		return nil
	}

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeList(t, nil, nil)

	std, out, _ := newDepListIO()
	code := callCredentialList(nil, std)
	if code != ExitOK {
		t.Fatalf("credentialList = %d; want ExitOK", code)
	}
	if !strings.Contains(out.String(), "unknown") {
		t.Errorf("expected state 'unknown' when daemon unreachable:\n%s", out.String())
	}
}

func TestCredentialListDepTargetNeverInTextOrJSON(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeList(t, nil, nil)

	const targetValue = "i-0123456789abcdef0"

	stdText, outText, _ := newDepListIO()
	callCredentialList(nil, stdText)
	if strings.Contains(outText.String(), targetValue) {
		t.Errorf("target value appeared in text output:\n%s", outText.String())
	}

	stdJSON, outJSON, _ := newDepListIO()
	callCredentialList([]string{"--json"}, stdJSON)
	if strings.Contains(outJSON.String(), targetValue) {
		t.Errorf("target value appeared in JSON output:\n%s", outJSON.String())
	}
}

func TestCredentialListDepsJSONFormat(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeList(t, []credential.Entry{
		{Name: "db", Kind: "postgres", TLS: "disable", Agents: []string{"claude-code"}},
	}, nil)

	std, out, _ := newDepListIO()
	code := callCredentialList([]string{"--json"}, std)
	if code != ExitOK {
		t.Fatalf("credentialList --json = %d; want %d", code, ExitOK)
	}

	var result struct {
		Credentials  []map[string]any `json:"credentials"`
		Dependencies []map[string]any `json:"dependencies"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	if result.Dependencies == nil {
		t.Fatal("JSON missing 'dependencies' key")
	}
	if len(result.Dependencies) != 1 {
		t.Fatalf("want 1 dep, got %d", len(result.Dependencies))
	}
	dep := result.Dependencies[0]
	for _, key := range []string{"name", "kind", "region", "profile", "state", "used_by", "secret"} {
		if _, ok := dep[key]; !ok {
			t.Errorf("dep JSON missing field %q; got %v", key, dep)
		}
	}
	if _, ok := dep["target"]; ok {
		t.Errorf("dep JSON must not contain 'target' field; got %v", dep)
	}
}

func TestCredentialListDepsJSONUsedBy(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeList(t, nil, nil)

	std, out, _ := newDepListIO()
	callCredentialList([]string{"--json"}, std)

	var result struct {
		Dependencies []map[string]any `json:"dependencies"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	if len(result.Dependencies) == 0 {
		t.Fatal("no deps in JSON")
	}
	usedBy, _ := result.Dependencies[0]["used_by"].([]any)
	if len(usedBy) != 1 || usedBy[0] != "db" {
		t.Errorf("used_by want [\"db\"], got %v", usedBy)
	}
}

func TestCredentialInspectDep(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeInspect(t, credential.Entry{}, credential.ErrResourceNotFound)

	std, out, _ := newDepListIO()
	code := callCredentialInspect([]string{"bastion"}, std)
	if code != ExitOK {
		t.Fatalf("credentialInspect bastion = %d; want %d", code, ExitOK)
	}
	text := out.String()
	if !strings.Contains(text, "bastion") {
		t.Errorf("dep inspect missing name: %s", text)
	}
	if !strings.Contains(text, "eu-west-1") {
		t.Errorf("dep inspect missing region: %s", text)
	}
	if !strings.Contains(text, "myprof") {
		t.Errorf("dep inspect missing profile: %s", text)
	}
}

func TestCredentialInspectDepTargetNeverInOutput(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeInspect(t, credential.Entry{}, credential.ErrResourceNotFound)

	const targetValue = "i-0123456789abcdef0"

	stdText, outText, _ := newDepListIO()
	callCredentialInspect([]string{"bastion"}, stdText)
	if strings.Contains(outText.String(), targetValue) {
		t.Errorf("target in text output: %s", outText.String())
	}

	stdJSON, outJSON, _ := newDepListIO()
	callCredentialInspect([]string{"bastion", "--json"}, stdJSON)
	if strings.Contains(outJSON.String(), targetValue) {
		t.Errorf("target in JSON output: %s", outJSON.String())
	}
}

func TestCredentialInspectDepJSONFields(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeInspect(t, credential.Entry{}, credential.ErrResourceNotFound)

	std, out, _ := newDepListIO()
	code := callCredentialInspect([]string{"bastion", "--json"}, std)
	if code != ExitOK {
		t.Fatalf("credentialInspect bastion --json = %d; want %d", code, ExitOK)
	}

	var dep map[string]any
	if err := json.Unmarshal(out.Bytes(), &dep); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	for _, key := range []string{"name", "kind", "region", "profile", "state", "used_by", "secret"} {
		if _, ok := dep[key]; !ok {
			t.Errorf("dep inspect JSON missing field %q; got %v", key, dep)
		}
	}
	if _, ok := dep["target"]; ok {
		t.Errorf("dep inspect JSON must not contain 'target'; got %v", dep)
	}
}

func TestCredentialListDepSecretEntryFields(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	exists := true
	dep := credential.DepEntry{
		Name:    "bastion",
		Kind:    "aws-ssm",
		Region:  "eu-west-1",
		Profile: "myprof",
		State:   "ready",
		UsedBy:  []string{"db"},
		Secret: credential.DepSecretEntry{
			Name:      "sag-dep-bastion.sso",
			Backend:   "podman",
			Exists:    &exists,
			CreatedAt: &now,
		},
	}
	out, err := json.Marshal(dep)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"name", "kind", "region", "profile", "state", "used_by", "secret"} {
		if _, ok := m[key]; !ok {
			t.Errorf("DepEntry JSON missing field %q", key)
		}
	}
	if _, ok := m["target"]; ok {
		t.Errorf("DepEntry JSON must not have 'target' field")
	}
	sec, _ := m["secret"].(map[string]any)
	if sec == nil {
		t.Fatal("secret field is nil")
	}
	for _, key := range []string{"name", "backend", "exists", "created_at"} {
		if _, ok := sec[key]; !ok {
			t.Errorf("DepSecretEntry JSON missing field %q", key)
		}
	}
}
