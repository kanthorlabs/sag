package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
)

func callCredentialList(args []string, std IO) int {
	fs := credentialListNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return credentialListRun(fs, positionals, std)
}

func callCredentialInspect(args []string, std IO) int {
	fs := credentialInspectNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return credentialInspectRun(fs, positionals, std)
}

func callCredentialDelete(args []string, std IO) int {
	return credentialDeleteRun(nil, args, std)
}

func callCredentialCreate(args []string, std IO) int {
	fs := credentialCreateNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return credentialCreateRun(fs, positionals, std)
}

func callCredentialRefresh(args []string, std IO) int {
	fs := credentialRefreshNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return credentialRefreshRun(fs, positionals, std)
}

func callCredentialLogin(args []string, std IO) int {
	for _, tc := range treeCmds {
		if len(tc.path) == 2 && tc.path[0] == "credential" && tc.path[1] == "login" {
			return dispatchTree(tc, args, std)
		}
	}
	panic("credential login not found in tree")
}

func callCredentialUpdate(args []string, std IO) int {
	fs := credentialUpdateNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return credentialUpdateRun(fs, positionals, std)
}

func fakeRunnerCfg() service.Config {
	return service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: "/tmp/fakecfg",
	}
}

func withFakeNoLockCfg(t *testing.T, cfg service.Config) {
	t.Helper()
	old := buildCfgNoLockFn
	buildCfgNoLockFn = func() (service.Config, func(), error) {
		return cfg, func() {}, nil
	}
	t.Cleanup(func() { buildCfgNoLockFn = old })
}

func withFakeList(t *testing.T, entries []credential.Entry, err error) {
	t.Helper()
	old := runCredentialList
	runCredentialList = func(_ context.Context, _ credential.ListOptions) ([]credential.Entry, error) {
		return entries, err
	}
	t.Cleanup(func() { runCredentialList = old })
}

func withFakeInspect(t *testing.T, entry credential.Entry, err error) {
	t.Helper()
	old := runCredentialInspect
	runCredentialInspect = func(_ context.Context, _ string, _ credential.InspectOptions) (credential.Entry, error) {
		return entry, err
	}
	t.Cleanup(func() { runCredentialInspect = old })
}

func TestCredentialListJSONEnvelope(t *testing.T) {
	entries := []credential.Entry{
		{Name: "mydb", Kind: "postgres", TLS: "disable", Agents: []string{"agent-a"}},
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeList(t, entries, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}

	code := callCredentialList([]string{"--json"}, std)
	if code != ExitOK {
		t.Fatalf("credentialList --json = %d; want %d", code, ExitOK)
	}

	var result struct {
		Credentials []map[string]any `json:"credentials"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	if len(result.Credentials) != 1 {
		t.Fatalf("want 1 credential, got %d", len(result.Credentials))
	}
	if result.Credentials[0]["name"] != "mydb" {
		t.Errorf("want name=mydb, got %v", result.Credentials[0]["name"])
	}
}

func TestCredentialListExitOnError(t *testing.T) {
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeList(t, nil, errors.New("storage unavailable"))

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callCredentialList([]string{"--json"}, std)
	if code != ExitFailure {
		t.Fatalf("credentialList with error = %d; want %d", code, ExitFailure)
	}
}

func TestCredentialInspectJSONObject(t *testing.T) {
	entry := credential.Entry{
		Name: "mydb", Kind: "postgres", TLS: "disable", Agents: []string{"agent-a"},
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeInspect(t, entry, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}

	code := callCredentialInspect([]string{"mydb", "--json"}, std)
	if code != ExitOK {
		t.Fatalf("credentialInspect --json = %d; want %d", code, ExitOK)
	}

	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	if result["name"] != "mydb" {
		t.Errorf("want name=mydb, got %v", result["name"])
	}
}

func TestCredentialInspectNotFoundExitsFailure(t *testing.T) {
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeInspect(t, credential.Entry{}, fmt.Errorf("resource unknown not found: %w", credential.ErrResourceNotFound))

	errOut := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        errOut,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}

	code := callCredentialInspect([]string{"unknown", "--json"}, std)
	if code != ExitFailure {
		t.Fatalf("credentialInspect not-found = %d; want %d", code, ExitFailure)
	}
	wantLine := "sag: resource unknown not found"
	if !strings.Contains(errOut.String(), wantLine) {
		t.Errorf("stderr = %q; want %q", errOut.String(), wantLine)
	}
}

func TestCredentialCreateMissingNameExitsUsage(t *testing.T) {
	std, _ := hostIO()
	code := callCredentialCreate([]string{}, std)
	if code != ExitUsage {
		t.Fatalf("callCredentialCreate (no args) = %d; want %d", code, ExitUsage)
	}
}

func TestCredentialCreateMissingKindExitsUsage(t *testing.T) {
	std, _ := hostIO()
	code := callCredentialCreate([]string{"mydb"}, std)
	if code != ExitUsage {
		t.Fatalf("callCredentialCreate (no --kind) = %d; want %d", code, ExitUsage)
	}
}

func TestCredentialCreateBadTLSExitsUsage(t *testing.T) {
	std, _ := hostIO()
	code := callCredentialCreate([]string{"mydb", "--kind", "postgres", "--tls", "badmode"}, std)
	if code != ExitUsage {
		t.Fatalf("callCredentialCreate (bad --tls) = %d; want %d", code, ExitUsage)
	}
}

func TestCredentialListAndInspectPassCAPem(t *testing.T) {
	withFakeNoLockCfg(t, fakeRunnerCfg())
	var listCA, inspectCA string
	oldList, oldInspect := runCredentialList, runCredentialInspect
	runCredentialList = func(_ context.Context, o credential.ListOptions) ([]credential.Entry, error) {
		listCA = o.CAPem
		return nil, nil
	}
	runCredentialInspect = func(_ context.Context, _ string, o credential.InspectOptions) (credential.Entry, error) {
		inspectCA = o.CAPem
		return credential.Entry{Name: "mydb"}, nil
	}
	t.Cleanup(func() { runCredentialList, runCredentialInspect = oldList, oldInspect })

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	callCredentialList(nil, std)
	callCredentialInspect([]string{"mydb"}, std)

	wantList := filepath.Join("/tmp/fakecfg", "ca.pem")
	if listCA != wantList {
		t.Errorf("list CAPem = %q; want %q", listCA, wantList)
	}
	if inspectCA != "" {
		t.Errorf("inspect CAPem = %q; want empty (B1: inspect does not pass CAPem)", inspectCA)
	}
}

func TestCredentialCreateDefaultTLSIsVerifyFull(t *testing.T) {
	fs := credentialCreateNewFlags()
	_, _ = parseInterspersed(fs, []string{"mydb", "--kind", "postgres"})
	if got := fs.Lookup("tls").Value.String(); got != "verify-full" {
		t.Errorf("default TLS = %q; want verify-full", got)
	}
}

func TestCredentialCreateBackendFlag(t *testing.T) {
	for _, be := range []string{"", "podman", "aws-sm"} {
		fs := credentialCreateNewFlags()
		args := []string{"mydb", "--kind", "postgres"}
		if be != "" {
			args = append(args, "--backend", be)
		}
		if _, err := parseInterspersed(fs, args); err != nil {
			t.Errorf("backend %q: parse error: %v", be, err)
		}
	}
	std, _ := hostIO()
	if code := callCredentialCreate([]string{"mydb", "--kind", "postgres", "--backend", "secret"}, std); code != ExitUsage {
		t.Errorf("--backend secret: want ExitUsage, got %d", code)
	}
}

func TestCredentialListDoesNotUseLock(t *testing.T) {
	lockCalled := false
	withFakeNoLockCfg(t, fakeRunnerCfg())

	oldLock := buildCfgFn
	buildCfgFn = func() (service.Config, func(), error) {
		lockCalled = true
		return fakeRunnerCfg(), func() {}, nil
	}
	t.Cleanup(func() { buildCfgFn = oldLock })

	withFakeList(t, nil, nil)

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	callCredentialList(nil, std)
	if lockCalled {
		t.Error("credentialList called the locking buildCfgFn; it must use buildCfgNoLockFn")
	}
}

func TestCredentialInspectDoesNotUseLock(t *testing.T) {
	lockCalled := false
	withFakeNoLockCfg(t, fakeRunnerCfg())

	oldLock := buildCfgFn
	buildCfgFn = func() (service.Config, func(), error) {
		lockCalled = true
		return fakeRunnerCfg(), func() {}, nil
	}
	t.Cleanup(func() { buildCfgFn = oldLock })

	withFakeInspect(t, credential.Entry{Name: "mydb"}, nil)

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	callCredentialInspect([]string{"mydb"}, std)
	if lockCalled {
		t.Error("credentialInspect called the locking buildCfgFn; it must use buildCfgNoLockFn")
	}
}

func TestCredentialListTextAllFields(t *testing.T) {
	ts := time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)
	trueBool := true
	falseBool := false
	entries := []credential.Entry{
		{
			Name:        "mydb",
			Kind:        "postgres",
			Description: "my desc",
			TLS:         "verify-full",
			Agents:      []string{"claude-code", "pi"},
			Secrets: []credential.SecretEntry{
				{
					Name:      "sag-res-mydb.conn",
					Backend:   "podman",
					Role:      "connection",
					Exists:    &trueBool,
					Owned:     true,
					CreatedAt: &ts,
					Mounted:   &falseBool,
				},
			},
		},
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeList(t, entries, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callCredentialList(nil, std)
	if code != ExitOK {
		t.Fatalf("credentialList = %d; want 0", code)
	}

	got := out.String()
	for _, want := range []string{"name:", "kind:", "description:", "tls:", "agents:"} {
		if !strings.Contains(got, want) {
			t.Errorf("list resource block missing field %q\nfull output:\n%s", want, got)
		}
	}
	for _, want := range []string{"NAME", "BACKEND", "ROLE", "EXISTS", "OWNED", "MOUNTED", "CREATED"} {
		if !strings.Contains(got, want) {
			t.Errorf("list secrets table missing column %q\nfull output:\n%s", want, got)
		}
	}
	for _, want := range []string{"mydb", "my desc", "verify-full", "claude-code,pi", "sag-res-mydb.conn", "podman", "connection", "2024-01-15T10:30:00Z"} {
		if !strings.Contains(got, want) {
			t.Errorf("list output missing value %q\nfull output:\n%s", want, got)
		}
	}
	if strings.Contains(got, "container_running:") {
		t.Errorf("list output must not contain 'container_running:'\nfull output:\n%s", got)
	}
}

func TestCredentialInspectTextContainerRunning(t *testing.T) {
	trueBool := true
	entry := credential.Entry{
		Name:             "mydb",
		Kind:             "postgres",
		TLS:              "disable",
		Agents:           []string{"agent-a"},
		ContainerRunning: &trueBool,
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeInspect(t, entry, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callCredentialInspect([]string{"mydb"}, std)
	if code != ExitOK {
		t.Fatalf("credentialInspect = %d; want 0", code)
	}

	got := out.String()
	if !strings.Contains(got, "container_running:") {
		t.Errorf("text output missing 'container_running:'\nfull output:\n%s", got)
	}
	if !strings.Contains(got, "true") {
		t.Errorf("text output missing 'true' for container_running\nfull output:\n%s", got)
	}
}

func TestCredentialListTextNullFields(t *testing.T) {
	entries := []credential.Entry{
		{
			Name:    "mydb",
			Kind:    "postgres",
			TLS:     "disable",
			Agents:  []string{"agent-a"},
			Secrets: []credential.SecretEntry{{Name: "sag-res-mydb.conn", Backend: "podman", Role: "connection"}},
		},
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeList(t, entries, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	callCredentialList(nil, std)

	got := out.String()
	nullCount := strings.Count(got, "-")
	if nullCount < 3 {
		t.Errorf("list secrets table: want at least 3 '-' for null exists/mounted/created; got %d\nfull output:\n%s", nullCount, got)
	}
}

func TestCredentialInspectTextNullSecretFields(t *testing.T) {
	entry := credential.Entry{
		Name:    "mydb",
		Kind:    "postgres",
		TLS:     "disable",
		Agents:  []string{"agent-a"},
		Secrets: []credential.SecretEntry{{Name: "sag-res-mydb.conn", Backend: "podman", Role: "connection"}},
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeInspect(t, entry, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	callCredentialInspect([]string{"mydb"}, std)

	got := out.String()
	nullCount := strings.Count(got, "-")
	if nullCount < 3 {
		t.Errorf("inspect secrets table: want at least 3 '-' for null exists/mounted/created; got %d\nfull output:\n%s", nullCount, got)
	}
}

func TestCredentialListEmptyPrintsNoCredentials(t *testing.T) {
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeList(t, nil, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callCredentialList(nil, std)
	if code != ExitOK {
		t.Fatalf("credentialList (empty) = %d; want 0", code)
	}
	got := out.String()
	if !strings.Contains(got, "no credentials") {
		t.Errorf("empty list: want 'no credentials'; got %q", got)
	}
}

func TestCredentialInspectPrettyBlockFields(t *testing.T) {
	ts := time.Date(2024, 3, 10, 8, 0, 0, 0, time.UTC)
	trueBool := true
	falseBool := false
	entry := credential.Entry{
		Name:        "mydb",
		Kind:        "postgres",
		Description: "primary database",
		TLS:         "verify-full",
		Agents:      []string{"claude-code"},
		Secrets: []credential.SecretEntry{
			{
				Name:      "sag-res-mydb.conn",
				Backend:   "podman",
				Role:      "connection",
				Exists:    &trueBool,
				Owned:     true,
				CreatedAt: &ts,
				Mounted:   &falseBool,
			},
		},
		ContainerRunning: &trueBool,
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeInspect(t, entry, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callCredentialInspect([]string{"mydb"}, std)
	if code != ExitOK {
		t.Fatalf("credentialInspect = %d; want 0", code)
	}

	got := out.String()
	for _, want := range []string{"name:", "kind:", "description:", "tls:", "agents:", "container_running:"} {
		if !strings.Contains(got, want) {
			t.Errorf("inspect block missing field %q\nfull output:\n%s", want, got)
		}
	}
	for _, want := range []string{"NAME", "BACKEND", "ROLE", "EXISTS", "OWNED", "MOUNTED", "CREATED"} {
		if !strings.Contains(got, want) {
			t.Errorf("inspect secrets table missing column %q\nfull output:\n%s", want, got)
		}
	}
	for _, want := range []string{"mydb", "postgres", "primary database", "verify-full", "claude-code", "sag-res-mydb.conn", "2024-03-10T08:00:00Z"} {
		if !strings.Contains(got, want) {
			t.Errorf("inspect output missing value %q\nfull output:\n%s", want, got)
		}
	}
}

func TestCredentialListJSONUnchanged(t *testing.T) {
	ts := time.Date(2024, 3, 10, 8, 0, 0, 0, time.UTC)
	trueBool := true
	entries := []credential.Entry{
		{
			Name:    "mydb",
			Kind:    "postgres",
			TLS:     "verify-full",
			Agents:  []string{"claude-code"},
			Secrets: []credential.SecretEntry{{Name: "sag-res-mydb.conn", Backend: "podman", Role: "connection", Exists: &trueBool, CreatedAt: &ts}},
		},
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeList(t, entries, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callCredentialList([]string{"--json"}, std)
	if code != ExitOK {
		t.Fatalf("credentialList --json = %d; want 0", code)
	}

	var result struct {
		Credentials []map[string]any `json:"credentials"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	if len(result.Credentials) != 1 {
		t.Fatalf("want 1 credential; got %d", len(result.Credentials))
	}
	c := result.Credentials[0]
	for _, key := range []string{"name", "kind", "tls", "agents", "secrets", "description"} {
		if _, ok := c[key]; !ok {
			t.Errorf("--json list entry missing key %q", key)
		}
	}
	if _, extra := c["STATUS"]; extra {
		t.Errorf("--json list entry must not have text-only STATUS field")
	}
	if _, extra := c["CREATED"]; extra {
		t.Errorf("--json list entry must not have text-only CREATED field")
	}
}

func TestCredentialInspectJSONUnchanged(t *testing.T) {
	trueBool := true
	entry := credential.Entry{
		Name:             "mydb",
		Kind:             "postgres",
		TLS:              "verify-full",
		Agents:           []string{"claude-code"},
		ContainerRunning: &trueBool,
	}
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeInspect(t, entry, nil)

	out := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        out,
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callCredentialInspect([]string{"mydb", "--json"}, std)
	if code != ExitOK {
		t.Fatalf("credentialInspect --json = %d; want 0", code)
	}

	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	for _, key := range []string{"name", "kind", "tls", "agents", "secrets", "container_running", "description"} {
		if _, ok := result[key]; !ok {
			t.Errorf("--json inspect entry missing key %q", key)
		}
	}
	if _, extra := result["CREATED"]; extra {
		t.Errorf("--json inspect entry must not have table column CREATED")
	}
}

func hostStd() IO {
	return IO{
		In:         strings.NewReader(""),
		Out:        io.Discard,
		Err:        io.Discard,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
}
