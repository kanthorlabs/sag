package credential

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/secret"
)

const updateBaseYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  my-dep:
    kind: aws-ssm
    target: i-1234
    region: us-east-1
    profile: dev
resources:
  mydb:
    kind: fakedb
    connection: secret:sag-res-mydb.conn
    tls: disable
    agents: [agent-a]
`

type fakeStorageWithList struct {
	*fakeStorage
	listResult []secret.Metadata
}

func (f *fakeStorageWithList) List(_ context.Context, selector map[string]string) ([]secret.Metadata, error) {
	var result []secret.Metadata
	for _, m := range f.listResult {
		match := true
		for k, v := range selector {
			if m.Labels[k] != v {
				match = false
				break
			}
		}
		if match {
			result = append(result, m)
		}
	}
	return result, nil
}

func makeListStorage(entries []secret.Metadata) *fakeStorageWithList {
	store := newFakeStorage()
	for _, e := range entries {
		store.entries[e.Name] = secret.NewCredential(e.Name, []byte("v"))
		store.labels[e.Name] = e.Labels
	}
	return &fakeStorageWithList{fakeStorage: store, listResult: entries}
}

func noopPodmanExec(_ context.Context, _ ...string) error { return nil }
func noopPipeCopy(_ context.Context, _, _ []string) error { return nil }

func baseUpdateOpts(t *testing.T, dir string) UpdateOptions {
	t.Helper()
	store := makeListStorage([]secret.Metadata{
		{Name: "sag-res-mydb.conn", Labels: map[string]string{
			"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection",
		}, CreatedAt: time.Now()},
	})
	return UpdateOptions{
		Name:         "mydb",
		CfgDir:       dir,
		Backend:      store,
		GroupStorage: func(string) secret.GroupStorage { return nil },
		ServiceStart: func(_ context.Context, _ io.Writer) error { return nil },
		PodmanExec:   noopPodmanExec,
		PipeCopy:     noopPipeCopy,
		OpenTTY:      func() (*os.File, error) { return nil, errors.New("no tty in tests") },
		Out:          io.Discard,
		Err:          io.Discard,
	}
}

func TestUpdateDescription(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	var out bytes.Buffer
	opts := baseUpdateOpts(t, dir)
	opts.Description = "new text"
	opts.HasDesc = true
	opts.Out = &out
	var configCheckCount int
	opts.configCheckFn = func(_ []byte) error {
		configCheckCount++
		return nil
	}

	if err := Update(context.Background(), opts); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if configCheckCount != 1 {
		t.Errorf("configCheckFn called %d times; want exactly 1", configCheckCount)
	}

	data, err := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "new text") {
		t.Errorf("sag.yaml does not contain description; got:\n%s", data)
	}
	if strings.Contains(out.String(), "v") {
		t.Errorf("output must not contain credential value")
	}
	if !strings.Contains(out.String(), "ok mydb; SAG restarted") {
		t.Errorf("output missing 'ok mydb; SAG restarted'; got: %s", out.String())
	}
}

func TestUpdateViaUnknownDep(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	snapshot, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))

	opts := baseUpdateOpts(t, dir)
	opts.Via = "unknown-dep"

	err := Update(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "dependency unknown-dep not found") {
		t.Fatalf("want dependency error, got %v", err)
	}

	after, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if !bytes.Equal(snapshot, after) {
		t.Error("sag.yaml changed on failure")
	}
}

func TestUpdateRollbackRestoredBytesExact(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	snapshot, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	snapshotHash := sha256.Sum256(snapshot)

	var restartCount int
	opts := baseUpdateOpts(t, dir)
	opts.Description = "trigger write"
	opts.HasDesc = true
	opts.PodmanExec = func(_ context.Context, args ...string) error {
		if len(args) >= 2 && args[len(args)-2] == "test" {
			return errors.New("injected resource test failure")
		}
		return nil
	}
	opts.ServiceStart = func(_ context.Context, _ io.Writer) error {
		restartCount++
		return nil
	}

	err := Update(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error from resource test failure")
	}

	after, readErr := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	afterHash := sha256.Sum256(after)
	if snapshotHash != afterHash {
		t.Errorf("sag.yaml not restored byte for byte after rollback")
	}
	if restartCount < 2 {
		t.Errorf("expected at least 2 service starts (apply + rollback), got %d", restartCount)
	}
}

func TestUpdateRenameNoTTYExits3(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	opts := baseUpdateOpts(t, dir)
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return nil, errors.New("no tty") }

	err := Update(context.Background(), opts)
	if err == nil || !errors.Is(err, prompt.ErrNoTerminal) {
		t.Fatalf("expected no-terminal error, got %v", err)
	}
}

func TestUpdateRenameWrongConfirmation(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)
	snapshot, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("wrong-name\n")
	_ = ttyW.Close()

	opts := baseUpdateOpts(t, dir)
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }

	err := Update(context.Background(), opts)
	if !errors.Is(err, ErrDeleteWrongName) {
		t.Fatalf("expected ErrDeleteWrongName, got %v", err)
	}

	after, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if !bytes.Equal(snapshot, after) {
		t.Error("sag.yaml changed on wrong confirmation")
	}
}

func TestUpdateRenameNewExists(t *testing.T) {
	dir := t.TempDir()
	yaml := updateBaseYAML + `  mydb-new:
    kind: fakedb
    connection: secret:sag-res-mydb-new.conn
    tls: disable
    agents: [agent-b]
`
	writeSAGYAML(t, dir, yaml)

	opts := baseUpdateOpts(t, dir)
	opts.Rename = "mydb-new"

	err := Update(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "resource mydb-new exists") {
		t.Fatalf("expected resource exists error, got %v", err)
	}
}

func TestUpdateRenameSecretConflict(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	store := makeListStorage([]secret.Metadata{
		{Name: "sag-res-mydb.conn", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection"}},
	})
	store.entries["sag-res-mydb-new.conn"] = secret.NewCredential("sag-res-mydb-new.conn", []byte("v2"))
	store.labels["sag-res-mydb-new.conn"] = map[string]string{"sag.resource": "mydb-new"}

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	opts := baseUpdateOpts(t, dir)
	opts.Backend = store
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }

	err := Update(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "rename conflict") {
		t.Fatalf("expected rename conflict error, got %v", err)
	}
}

func TestUpdateRenameRollbackRestoresBytesExact(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	snapshot, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	snapshotHash := sha256.Sum256(snapshot)

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	var restartCount int
	opts := baseUpdateOpts(t, dir)
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	opts.PodmanExec = func(_ context.Context, args ...string) error {
		if len(args) >= 2 && args[len(args)-2] == "test" {
			return errors.New("injected test failure")
		}
		return nil
	}
	opts.ServiceStart = func(_ context.Context, _ io.Writer) error {
		restartCount++
		return nil
	}

	err := Update(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error")
	}

	after, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	afterHash := sha256.Sum256(after)
	if snapshotHash != afterHash {
		t.Errorf("sag.yaml not restored byte for byte after rename rollback")
	}
}

func TestUpdatePipeCopyNeverReadsValue(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	var pipeCopyCalled bool
	var catArgs, createArgs []string

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	opts := baseUpdateOpts(t, dir)
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	opts.PipeCopy = func(_ context.Context, cat []string, create []string) error {
		pipeCopyCalled = true
		catArgs = cat
		createArgs = create
		return nil
	}

	_ = Update(context.Background(), opts)

	if !pipeCopyCalled {
		t.Fatal("PipeCopy was not called for Podman secret copy")
	}
	for _, a := range append(catArgs, createArgs...) {
		if strings.Contains(strings.ToLower(a), "showsecret") {
			t.Errorf("pipe args contain showsecret: %v", append(catArgs, createArgs...))
		}
	}
}

func TestUpdateRenameWithDescription(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	var configCheckCount int
	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	opts := baseUpdateOpts(t, dir)
	opts.Rename = "mydb-new"
	opts.Description = "text"
	opts.HasDesc = true
	opts.Agents = []string{"other-sub"}
	opts.HasAgents = true
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	opts.configCheckFn = func(_ []byte) error {
		configCheckCount++
		return nil
	}

	if err := Update(context.Background(), opts); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if configCheckCount != 1 {
		t.Errorf("configCheckFn called %d times; want exactly 1", configCheckCount)
	}

	data, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if !strings.Contains(string(data), "text") {
		t.Error("description not in sag.yaml after rename")
	}
	if !strings.Contains(string(data), "mydb-new") {
		t.Error("new name not in sag.yaml after rename")
	}
	if strings.Contains(string(data), "\nmydb:\n") {
		t.Error("old name still in sag.yaml after rename")
	}
}

func TestUpdateGroupReadOnly(t *testing.T) {
	dir := t.TempDir()
	groupYAML := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  groups:
    mygroup:
      backend: podman
      item: sag-group-item
      writable: false
resources:
  mydb:
    kind: fakedb
    connection: secret:sag-group-item#mydb.conn
    tls: disable
    agents: [agent-a]
`
	writeSAGYAML(t, dir, groupYAML)

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	store := makeListStorage(nil)
	opts := baseUpdateOpts(t, dir)
	opts.Backend = store
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }

	err := Update(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only group error, got %v", err)
	}
}

func TestUpdateRenameRollbackDeletesNewSecrets(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	store := makeListStorage([]secret.Metadata{
		{Name: "sag-res-mydb.conn", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection"}},
	})

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	opts := baseUpdateOpts(t, dir)
	opts.Backend = store
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	opts.PipeCopy = func(_ context.Context, _, _ []string) error {
		store.entries["sag-res-mydb-new.conn"] = secret.NewCredential("sag-res-mydb-new.conn", []byte("v"))
		return nil
	}
	opts.PodmanExec = func(_ context.Context, args ...string) error {
		if len(args) >= 2 && args[len(args)-2] == "test" {
			return errors.New("injected test failure")
		}
		return nil
	}

	err := Update(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error")
	}

	if _, exists := store.entries["sag-res-mydb-new.conn"]; exists {
		t.Error("rollback did not delete new secret sag-res-mydb-new.conn")
	}
}

func TestUpdateAgentValidation(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	store := makeListStorage([]secret.Metadata{
		{Name: "sag-res-mydb.conn", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection"}},
	})
	opts := baseUpdateOpts(t, dir)
	opts.Backend = store
	opts.Agents = []string{"INVALID_AGENT"}
	opts.HasAgents = true

	err := Update(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "invalid agent") {
		t.Fatalf("expected invalid agent error, got %v", err)
	}
}

func TestUpdateRenameWarnUnownedPodman(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	store := makeListStorage([]secret.Metadata{
		{Name: "sag-res-mydb.conn", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection"}},
		{Name: "sag-res-mydb.tls", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "tls"}},
	})

	otherResYAML := updateBaseYAML + `  otherdb:
    kind: fakedb
    connection: secret:sag-res-mydb.tls
    tls: disable
    agents: [agent-b]
`
	writeSAGYAML(t, dir, otherResYAML)

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	var out bytes.Buffer
	opts := baseUpdateOpts(t, dir)
	opts.Backend = store
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	opts.Out = &out

	_ = Update(context.Background(), opts)

	wantSubstr := "warn secret sag-res-mydb.tls is not owned; remove it with: podman secret rm sag-res-mydb.tls"
	if !strings.Contains(out.String(), wantSubstr) {
		t.Errorf("output missing unowned warn line; got:\n%s", out.String())
	}
}

func TestUpdateRenameWarnUnownedAWS(t *testing.T) {
	dir := t.TempDir()
	awsYAML := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-creds
resources:
  mydb:
    kind: fakedb
    connection: aws-sm:sag/mydb/conn
    tls: disable
    agents: [agent-a]
  otherdb:
    kind: fakedb
    connection: aws-sm:sag/mydb/extra
    tls: disable
    agents: [agent-b]
`
	writeSAGYAML(t, dir, awsYAML)

	podmanStore := makeListStorage(nil)
	awsStore := makeListStorage([]secret.Metadata{
		{Name: "sag/mydb/conn", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection"}},
		{Name: "sag/mydb/extra", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "extra"}},
	})

	otherResStore := makeListStorage([]secret.Metadata{
		{Name: "sag/mydb/conn", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection"}},
		{Name: "sag/mydb/extra", Labels: map[string]string{"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "extra"}},
	})
	otherResStore.entries["sag/otherdb/ref"] = secret.NewCredential("sag/otherdb/ref", []byte("v"))

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	var out bytes.Buffer
	opts := baseUpdateOpts(t, dir)
	opts.Backend = podmanStore
	opts.AWSBackend = otherResStore
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	opts.Out = &out
	opts.PodmanExec = func(_ context.Context, _ ...string) error { return nil }

	_ = awsStore
	_ = Update(context.Background(), opts)

	wantSubstr := "warn secret sag/mydb/extra is not owned; remove it with: aws secretsmanager delete-secret"
	if !strings.Contains(out.String(), wantSubstr) {
		t.Errorf("output missing unowned aws warn line; got:\n%s", out.String())
	}
}
