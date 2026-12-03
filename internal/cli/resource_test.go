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

func callResourceList(args []string, std IO) int {
	fs := resourceListNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return resourceListRun(fs, positionals, std)
}

func callResourceInspect(args []string, std IO) int {
	fs := resourceInspectNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return resourceInspectRun(fs, positionals, std)
}

func callResourceDelete(args []string, std IO) int {
	return resourceDeleteRun(nil, args, std)
}

func callResourceCreate(args []string, std IO) int {
	fs := resourceCreateNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return resourceCreateRun(fs, positionals, std)
}

func callDependencyRefresh(args []string, std IO) int {
	fs := dependencyRefreshNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return dependencyRefreshRun(fs, positionals, std)
}

func callDependencyLogin(args []string, std IO) int {
	for _, tc := range treeCmds {
		if len(tc.path) == 2 && tc.path[0] == "dependency" && tc.path[1] == "login" {
			return dispatchTree(tc, args, std)
		}
	}
	panic("dependency login not found in tree")
}

func callResourceUpdate(args []string, std IO) int {
	fs := resourceUpdateNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return resourceUpdateRun(fs, positionals, std)
}

func fakeRunnerCfg() service.Config {
	return service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: "/tmp/fakecfg",
	}
}

func fakeRunnerCfgDir(cfgDir string) service.Config {
	return service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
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

func TestResourceListJSONEnvelope(t *testing.T) {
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

	code := callResourceList([]string{"--json"}, std)
	if code != ExitOK {
		t.Fatalf("resourceList --json = %d; want %d", code, ExitOK)
	}

	var result struct {
		Resources []map[string]any `json:"resources"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	if len(result.Resources) != 1 {
		t.Fatalf("want 1 resource, got %d", len(result.Resources))
	}
	if result.Resources[0]["name"] != "mydb" {
		t.Errorf("want name=mydb, got %v", result.Resources[0]["name"])
	}
}

func TestResourceListExitOnError(t *testing.T) {
	withFakeNoLockCfg(t, fakeRunnerCfg())
	withFakeList(t, nil, errors.New("storage unavailable"))

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callResourceList([]string{"--json"}, std)
	if code != ExitFailure {
		t.Fatalf("resourceList with error = %d; want %d", code, ExitFailure)
	}
}

func TestResourceInspectJSONObject(t *testing.T) {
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

	code := callResourceInspect([]string{"mydb", "--json"}, std)
	if code != ExitOK {
		t.Fatalf("resourceInspect --json = %d; want %d", code, ExitOK)
	}

	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	if result["name"] != "mydb" {
		t.Errorf("want name=mydb, got %v", result["name"])
	}
}

func TestResourceInspectNotFoundExitsFailure(t *testing.T) {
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

	code := callResourceInspect([]string{"unknown", "--json"}, std)
	if code != ExitFailure {
		t.Fatalf("resourceInspect not-found = %d; want %d", code, ExitFailure)
	}
	wantLine := "sag: resource unknown not found"
	if !strings.Contains(errOut.String(), wantLine) {
		t.Errorf("stderr = %q; want %q", errOut.String(), wantLine)
	}
}

func TestResourceCreateMissingNameExitsUsage(t *testing.T) {
	std, _ := hostIO()
	code := callResourceCreate([]string{}, std)
	if code != ExitUsage {
		t.Fatalf("callResourceCreate (no args) = %d; want %d", code, ExitUsage)
	}
}

func TestResourceCreateMissingKindExitsUsage(t *testing.T) {
	std, _ := hostIO()
	code := callResourceCreate([]string{"mydb"}, std)
	if code != ExitUsage {
		t.Fatalf("callResourceCreate (no --kind) = %d; want %d", code, ExitUsage)
	}
}

func TestResourceCreateBadTLSExitsUsage(t *testing.T) {
	std, _ := hostIO()
	code := callResourceCreate([]string{"mydb", "--kind", "postgres", "--tls", "badmode"}, std)
	if code != ExitUsage {
		t.Fatalf("callResourceCreate (bad --tls) = %d; want %d", code, ExitUsage)
	}
}

func TestResourceListAndInspectPassCAPem(t *testing.T) {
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
	callResourceList(nil, std)
	callResourceInspect([]string{"mydb"}, std)

	wantList := filepath.Join("/tmp/fakecfg", "ca.pem")
	if listCA != wantList {
		t.Errorf("list CAPem = %q; want %q", listCA, wantList)
	}
	if inspectCA != "" {
		t.Errorf("inspect CAPem = %q; want empty (B1: inspect does not pass CAPem)", inspectCA)
	}
}

func TestResourceCreateDefaultTLSIsVerifyFull(t *testing.T) {
	fs := resourceCreateNewFlags()
	_, _ = parseInterspersed(fs, []string{"mydb", "--kind", "postgres"})
	if got := fs.Lookup("tls").Value.String(); got != "verify-full" {
		t.Errorf("default TLS = %q; want verify-full", got)
	}
}

func TestResourceCreateBackendFlag(t *testing.T) {
	for _, be := range []string{"", "podman", "aws-sm"} {
		fs := resourceCreateNewFlags()
		args := []string{"mydb", "--kind", "postgres"}
		if be != "" {
			args = append(args, "--backend", be)
		}
		if _, err := parseInterspersed(fs, args); err != nil {
			t.Errorf("backend %q: parse error: %v", be, err)
		}
	}
	std, _ := hostIO()
	if code := callResourceCreate([]string{"mydb", "--kind", "postgres", "--backend", "secret"}, std); code != ExitUsage {
		t.Errorf("--backend secret: want ExitUsage, got %d", code)
	}
}

func TestResourceListDoesNotUseLock(t *testing.T) {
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
	callResourceList(nil, std)
	if lockCalled {
		t.Error("resourceList called the locking buildCfgFn; it must use buildCfgNoLockFn")
	}
}

func TestResourceInspectDoesNotUseLock(t *testing.T) {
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
	callResourceInspect([]string{"mydb"}, std)
	if lockCalled {
		t.Error("resourceInspect called the locking buildCfgFn; it must use buildCfgNoLockFn")
	}
}

func TestResourceListTextAllFields(t *testing.T) {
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
	code := callResourceList(nil, std)
	if code != ExitOK {
		t.Fatalf("resourceList = %d; want 0", code)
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

func TestResourceInspectTextContainerRunning(t *testing.T) {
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
	code := callResourceInspect([]string{"mydb"}, std)
	if code != ExitOK {
		t.Fatalf("resourceInspect = %d; want 0", code)
	}

	got := out.String()
	if !strings.Contains(got, "container_running:") {
		t.Errorf("text output missing 'container_running:'\nfull output:\n%s", got)
	}
	if !strings.Contains(got, "true") {
		t.Errorf("text output missing 'true' for container_running\nfull output:\n%s", got)
	}
}

func TestResourceListTextNullFields(t *testing.T) {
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
	callResourceList(nil, std)

	got := out.String()
	nullCount := strings.Count(got, "-")
	if nullCount < 3 {
		t.Errorf("list secrets table: want at least 3 '-' for null exists/mounted/created; got %d\nfull output:\n%s", nullCount, got)
	}
}

func TestResourceInspectTextNullSecretFields(t *testing.T) {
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
	callResourceInspect([]string{"mydb"}, std)

	got := out.String()
	nullCount := strings.Count(got, "-")
	if nullCount < 3 {
		t.Errorf("inspect secrets table: want at least 3 '-' for null exists/mounted/created; got %d\nfull output:\n%s", nullCount, got)
	}
}

func TestResourceListEmptyPrintsNoResources(t *testing.T) {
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
	code := callResourceList(nil, std)
	if code != ExitOK {
		t.Fatalf("resourceList (empty) = %d; want 0", code)
	}
	got := out.String()
	if !strings.Contains(got, "no resources") {
		t.Errorf("empty list: want 'no resources'; got %q", got)
	}
}

func TestResourceInspectPrettyBlockFields(t *testing.T) {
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
	code := callResourceInspect([]string{"mydb"}, std)
	if code != ExitOK {
		t.Fatalf("resourceInspect = %d; want 0", code)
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

func TestResourceListJSONUnchanged(t *testing.T) {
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
	code := callResourceList([]string{"--json"}, std)
	if code != ExitOK {
		t.Fatalf("resourceList --json = %d; want 0", code)
	}

	var result struct {
		Resources []map[string]any `json:"resources"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse JSON: %v\noutput: %s", err, out.String())
	}
	if len(result.Resources) != 1 {
		t.Fatalf("want 1 resource; got %d", len(result.Resources))
	}
	c := result.Resources[0]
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

func TestResourceInspectJSONUnchanged(t *testing.T) {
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
	code := callResourceInspect([]string{"mydb", "--json"}, std)
	if code != ExitOK {
		t.Fatalf("resourceInspect --json = %d; want 0", code)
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

func TestResourceCreateAWSSSMRefusal(t *testing.T) {
	errOut := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        errOut,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callResourceCreate([]string{"bastion", "--kind", "aws-ssm"}, std)
	if code != ExitUsage {
		t.Fatalf("resource create --kind aws-ssm = %d; want ExitUsage", code)
	}
	if !strings.Contains(errOut.String(), "dependency kind") {
		t.Errorf("stderr = %q; want 'dependency kind' message", errOut.String())
	}
}

func TestResourceInspectDepNameExitsFailure(t *testing.T) {
	cfgDir, cleanup := setupDepListTest(t)
	defer cleanup()

	withFakeNoLockCfg(t, fakeRunnerCfgDir(cfgDir))
	withFakeInspect(t, credential.Entry{}, credential.ErrResourceNotFound)

	errOut := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        errOut,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callResourceInspect([]string{"bastion"}, std)
	if code != ExitFailure {
		t.Fatalf("resource inspect <dep-name> = %d; want ExitFailure", code)
	}
	if !strings.Contains(errOut.String(), "resource bastion not found") {
		t.Errorf("stderr = %q; want 'resource bastion not found'", errOut.String())
	}
}
