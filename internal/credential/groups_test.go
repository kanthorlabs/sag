package credential

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/rdsca"
	"github.com/kanthorlabs/sag/internal/secret"
)

type fakeGroupPut struct {
	name   string
	labels map[string]string
}

type fakeGroupStorage struct {
	mu      sync.Mutex
	items   map[string]fakeGroupItem
	puts    []fakeGroupPut
	deletes []string
}

type fakeGroupItem struct {
	blob   []byte
	token  string
	labels map[string]string
}

func newFakeGroupStorage() *fakeGroupStorage {
	return &fakeGroupStorage{items: map[string]fakeGroupItem{}}
}

func (f *fakeGroupStorage) Put(_ context.Context, name string, _ secret.Credential, labels map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	lblCopy := make(map[string]string, len(labels))
	for k, v := range labels {
		lblCopy[k] = v
	}
	f.puts = append(f.puts, fakeGroupPut{name: name, labels: lblCopy})
	f.items[name] = fakeGroupItem{blob: []byte("stored"), token: "t-put", labels: lblCopy}
	return nil
}

func (f *fakeGroupStorage) Load(_ context.Context, _ string) (secret.Credential, error) {
	return secret.Credential{}, nil
}

func (f *fakeGroupStorage) Delete(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, name)
	delete(f.items, name)
	return nil
}

func (f *fakeGroupStorage) Metadata(_ context.Context, name string) (secret.Metadata, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[name]; ok {
		return secret.Metadata{Name: name}, nil
	}
	return secret.Metadata{}, secret.ErrNotFound
}

func (f *fakeGroupStorage) List(_ context.Context, _ map[string]string) ([]secret.Metadata, error) {
	return nil, nil
}

func (f *fakeGroupStorage) InitGroup(_ context.Context, item string, labels map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.items[item]; !ok {
		f.items[item] = fakeGroupItem{blob: []byte("{}"), token: "t0", labels: labels}
	}
	return nil
}

func (f *fakeGroupStorage) ReadGroup(_ context.Context, item string) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	gi, ok := f.items[item]
	if !ok {
		return nil, "", secret.ErrNotFound
	}
	cp := make([]byte, len(gi.blob))
	copy(cp, gi.blob)
	return cp, gi.token, nil
}

func (f *fakeGroupStorage) WriteGroup(_ context.Context, item, token string, blob []byte, labels map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	gi, ok := f.items[item]
	if !ok || gi.token != token {
		return secret.ErrConflict
	}
	newToken := token + "1"
	cp := make([]byte, len(blob))
	copy(cp, blob)
	f.items[item] = fakeGroupItem{blob: cp, token: newToken, labels: labels}
	return nil
}

func (f *fakeGroupStorage) getBlob(item string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.items[item].blob
}

func TestListGroupedOwned(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  groups:
    personal:
      backend: podman
      item: sag-group-personal
      writable: true
    shared:
      backend: podman
      item: sag-group-shared
      writable: false
resources:
  orders:
    kind: fakedb
    connection: secret:sag-group-personal#orders.conn
    agents: [agent-a]
  users:
    kind: fakedb
    connection: secret:sag-group-shared#users.conn
    agents: [agent-a]
`)
	backend := &fakeBackend{metas: map[string]secret.Metadata{
		"sag-group-personal": {Name: "sag-group-personal"},
		"sag-group-shared":   {Name: "sag-group-shared"},
	}}
	opts := ListOptions{
		SAGYaml: filepath.Join(dir, "sag.yaml"),
		Backend: backend,
		Podman:  &fakePodman{},
	}
	entries, err := List(context.Background(), opts)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	for _, e := range entries {
		for _, se := range e.Secrets {
			switch e.Name {
			case "orders":
				if !se.Owned {
					t.Errorf("orders: owned = false; want true (writable group)")
				}
			case "users":
				if se.Owned {
					t.Errorf("users: owned = true; want false (read-only group)")
				}
			}
		}
	}

	if backend.loadCalled {
		t.Error("Load was called; must not be called for grouped refs")
	}
}

func TestRollbackGroupedAddKey(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, `version: 1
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
  other:
    kind: fakedb
    connection: secret:sag-test-sg-personal#other.conn
    agents: [agent-a]
`)

	gs := newFakeGroupStorage()
	if err := gs.InitGroup(context.Background(), "sag-test-sg-personal", map[string]string{"sag.group": "personal"}); err != nil {
		t.Fatalf("InitGroup: %v", err)
	}
	blob := []byte(`{"other.conn":"v-other"}`)
	_, tok, err := gs.ReadGroup(context.Background(), "sag-test-sg-personal")
	if err != nil {
		t.Fatalf("ReadGroup: %v", err)
	}
	if err := gs.WriteGroup(context.Background(), "sag-test-sg-personal", tok, blob, map[string]string{"sag.group": "personal"}); err != nil {
		t.Fatalf("WriteGroup: %v", err)
	}

	store := newFakeStorage()
	failStart := errors.New("injected service start failure")
	var startCalls int

	opts := CreateOptions{
		Name:          "orders",
		Kind:          "fakedb",
		Agents:        []string{"agent-a"},
		TLS:           core.TLSDisable,
		CfgDir:        dir,
		Group:         "personal",
		GroupItem:     "sag-test-sg-personal",
		GroupBackend:  "podman",
		GroupWritable: true,
		GroupStorage:  gs,
		Storage:       store,
		KindLookup:    func(k string) (core.CredentialKind, bool) { return fakeKind{}, k == "fakedb" },
		CheckCred: func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, _ []byte, _ string) error {
			return nil
		},
		ServiceStart: func(_ context.Context, _ io.Writer) error {
			startCalls++
			if startCalls == 1 {
				return failStart
			}
			return nil
		},
		ContainerRun: fakeContainerRunning,
		StdinReader:  strings.NewReader("my-password\n"),
		IsStdinTerm:  false,
		Stdin:        true,
		Out:          io.Discard,
		Err:          io.Discard,
	}

	createErr := Create(context.Background(), opts)
	if createErr == nil {
		t.Fatal("Create: want error from service start, got nil")
	}

	yamlData, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if strings.Contains(string(yamlData), "orders") {
		t.Error("sag.yaml still contains orders after rollback")
	}

	itemBlob := gs.getBlob("sag-test-sg-personal")
	var m map[string]string
	if err := json.Unmarshal(itemBlob, &m); err != nil {
		t.Fatalf("group item JSON: %v", err)
	}
	if _, ok := m["other.conn"]; !ok {
		t.Error("other.conn was removed from group item during rollback")
	}
	if _, ok := m["orders.conn"]; ok {
		t.Error("orders.conn was not removed from group item during rollback")
	}
}

func TestExistingKeyReadOnlyGroup(t *testing.T) {
	t.Run("podman", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  groups:
    shared:
      backend: podman
      item: sag-group-shared
      writable: false
resources: {}
`)
		gs := newFakeGroupStorage()
		store := newFakeStorage()
		var serviceStartCalled bool

		opts := CreateOptions{
			Name:          "infra-db",
			Kind:          "fakedb",
			Agents:        []string{"agent-a"},
			TLS:           core.TLSDisable,
			CfgDir:        dir,
			Group:         "shared",
			GroupItem:     "sag-group-shared",
			GroupBackend:  "podman",
			GroupWritable: false,
			GroupStorage:  gs,
			ExistingKey:   "infra-db.conn",
			Storage:       store,
			KindLookup:    func(k string) (core.CredentialKind, bool) { return fakeKind{}, k == "fakedb" },
			CheckCred: func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, _ []byte, _ string) error {
				return nil
			},
			ServiceStart: func(_ context.Context, _ io.Writer) error {
				serviceStartCalled = true
				return nil
			},
			ContainerRun: fakeContainerRunning,
			StdinReader:  strings.NewReader(""),
			IsStdinTerm:  false,
			Out:          io.Discard,
			Err:          io.Discard,
		}

		if err := Create(context.Background(), opts); err != nil {
			t.Fatalf("Create: %v", err)
		}

		yamlData, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
		if !strings.Contains(string(yamlData), "secret:sag-group-shared#infra-db.conn") {
			t.Errorf("sag.yaml missing grouped connection ref; got:\n%s", string(yamlData))
		}

		if len(store.entries) > 0 {
			t.Errorf("backend has entries after --existing-key: %v", store.entries)
		}
		if len(store.deleted) > 0 {
			t.Errorf("backend has deletions after --existing-key: %v", store.deleted)
		}
		if gs.items["sag-group-shared"].blob != nil {
			t.Error("GroupStorage was written for --existing-key on read-only group")
		}

		if !serviceStartCalled {
			t.Error("service start not called after --existing-key create")
		}
	})

	t.Run("aws-sm", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-creds
  groups:
    team:
      backend: aws-sm
      item: sag/groups/team
      writable: false
resources: {}
`)
		gs := newFakeGroupStorage()
		store := newFakeStorage()

		opts := CreateOptions{
			Name:          "infra-db",
			Kind:          "fakedb",
			Agents:        []string{"agent-a"},
			TLS:           core.TLSDisable,
			CfgDir:        dir,
			Group:         "team",
			GroupItem:     "sag/groups/team",
			GroupBackend:  "aws-sm",
			GroupWritable: false,
			GroupStorage:  gs,
			ExistingKey:   "infra-db.conn",
			Storage:       store,
			KindLookup:    func(k string) (core.CredentialKind, bool) { return fakeKind{}, k == "fakedb" },
			CheckCred: func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, _ []byte, _ string) error {
				return nil
			},
			ServiceStart: func(_ context.Context, _ io.Writer) error { return nil },
			ContainerRun: fakeContainerRunning,
			StdinReader:  strings.NewReader(""),
			IsStdinTerm:  false,
			Out:          io.Discard,
			Err:          io.Discard,
		}

		if err := Create(context.Background(), opts); err != nil {
			t.Fatalf("Create aws-sm: %v", err)
		}

		yamlData, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
		if !strings.Contains(string(yamlData), "aws-sm:sag/groups/team#infra-db.conn") {
			t.Errorf("sag.yaml missing aws-sm grouped ref; got:\n%s", string(yamlData))
		}

		if len(store.entries) > 0 || len(store.deleted) > 0 {
			t.Error("backend had mutations for --existing-key on aws-sm group")
		}
	})
}

func TestInterruptedGroupedDelete(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
resources:
  other:
    kind: fakedb
    connection: secret:sag-res-other.conn
    agents: [agent-a]
`)

	pendingDir := filepath.Join(dir, "delete-pending")
	if err := os.MkdirAll(pendingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pendingData := `{"name":"orders","was_running":false,"unowned":[],"owned_group_refs":[{"item":"sag-test-sg-personal","key":"orders.conn","group":"personal"}]}`
	if err := os.WriteFile(filepath.Join(pendingDir, "orders.json"), []byte(pendingData), 0o600); err != nil {
		t.Fatal(err)
	}

	gs := newFakeGroupStorage()
	if err := gs.InitGroup(context.Background(), "sag-test-sg-personal", map[string]string{"sag.group": "personal"}); err != nil {
		t.Fatalf("InitGroup: %v", err)
	}
	blob := []byte(`{"orders.conn":"v-orders","other.conn":"v-other"}`)
	_, tok, err := gs.ReadGroup(context.Background(), "sag-test-sg-personal")
	if err != nil {
		t.Fatalf("ReadGroup: %v", err)
	}
	if err := gs.WriteGroup(context.Background(), "sag-test-sg-personal", tok, blob, map[string]string{"sag.group": "personal"}); err != nil {
		t.Fatalf("WriteGroup: %v", err)
	}

	ds := &deleteStorage{metas: map[string]secret.Metadata{}}
	tty := writeTTY(t, "orders\n")

	opts := DeleteOptions{
		CfgDir:        dir,
		Backend:       ds,
		GroupStorages: map[string]secret.GroupStorage{"personal": gs},
		Podman:        &fakePodmanCmd{running: false},
		Out:           io.Discard,
		Err:           io.Discard,
	}

	if err := Delete(context.Background(), "orders", tty, opts); err != nil {
		t.Fatalf("second delete: %v", err)
	}

	itemBlob := gs.getBlob("sag-test-sg-personal")
	var m map[string]string
	if err := json.Unmarshal(itemBlob, &m); err != nil {
		t.Fatalf("group item JSON after delete: %v", err)
	}
	if _, ok := m["orders.conn"]; ok {
		t.Error("orders.conn still in group item after second delete")
	}
	if _, ok := m["other.conn"]; !ok {
		t.Error("other.conn was removed from group item")
	}

	if _, err := os.Stat(filepath.Join(pendingDir, "orders.json")); err == nil {
		t.Error("pending record still exists after second delete")
	}
}

func TestPendingRecordGroupRefs(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, `version: 1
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
  orders:
    kind: fakedb
    connection: secret:sag-test-sg-personal#orders.conn
    agents: [agent-a]
`)

	gs := newFakeGroupStorage()
	if err := gs.InitGroup(context.Background(), "sag-test-sg-personal", map[string]string{"sag.group": "personal"}); err != nil {
		t.Fatalf("InitGroup: %v", err)
	}
	blob := []byte(`{"orders.conn":"v-orders","other.conn":"v-other"}`)
	_, tok, err := gs.ReadGroup(context.Background(), "sag-test-sg-personal")
	if err != nil {
		t.Fatalf("ReadGroup: %v", err)
	}
	if err := gs.WriteGroup(context.Background(), "sag-test-sg-personal", tok, blob, map[string]string{"sag.group": "personal"}); err != nil {
		t.Fatalf("WriteGroup: %v", err)
	}

	failStart := errors.New("injected service start failure")
	ds := &deleteStorage{metas: map[string]secret.Metadata{}}

	opts := DeleteOptions{
		CfgDir:        dir,
		Backend:       ds,
		GroupStorages: map[string]secret.GroupStorage{"personal": gs},
		Podman:        &fakePodmanCmd{running: true},
		ServiceStart: func(_ context.Context, _ io.Writer) error {
			return failStart
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	tty1 := writeTTY(t, "orders\n")
	firstErr := Delete(context.Background(), "orders", tty1, opts)
	if firstErr == nil {
		t.Fatal("first delete: want error from service start, got nil")
	}

	pendingPath := filepath.Join(dir, "delete-pending", "orders.json")
	pendingData, readErr := os.ReadFile(pendingPath)
	if readErr != nil {
		t.Fatalf("pending record not written: %v", readErr)
	}
	var rec pendingRecord
	if jsonErr := json.Unmarshal(pendingData, &rec); jsonErr != nil {
		t.Fatalf("pending record JSON: %v", jsonErr)
	}
	if len(rec.OwnedGroupRefs) == 0 {
		t.Fatal("owned_group_refs empty in pending record after first delete")
	}
	if rec.OwnedGroupRefs[0].Key != "orders.conn" {
		t.Errorf("owned_group_refs[0].Key = %q; want orders.conn", rec.OwnedGroupRefs[0].Key)
	}
	if rec.OwnedGroupRefs[0].Group != "personal" {
		t.Errorf("owned_group_refs[0].Group = %q; want personal", rec.OwnedGroupRefs[0].Group)
	}

	opts2 := DeleteOptions{
		CfgDir:        dir,
		Backend:       ds,
		GroupStorages: map[string]secret.GroupStorage{"personal": gs},
		Podman:        &fakePodmanCmd{running: false},
		Out:           io.Discard,
		Err:           io.Discard,
	}

	tty2 := writeTTY(t, "orders\n")
	if err := Delete(context.Background(), "orders", tty2, opts2); err != nil {
		t.Fatalf("second delete: %v", err)
	}

	itemBlob := gs.getBlob("sag-test-sg-personal")
	var m map[string]string
	if err := json.Unmarshal(itemBlob, &m); err != nil {
		t.Fatalf("group item JSON after second delete: %v", err)
	}
	if _, ok := m["orders.conn"]; ok {
		t.Error("orders.conn still in group item after second delete")
	}
	if _, ok := m["other.conn"]; !ok {
		t.Error("other.conn was removed from group item")
	}

	if _, statErr := os.Stat(pendingPath); statErr == nil {
		t.Error("pending record still exists after second delete")
	}
}

const groupedCAYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  groups:
    personal:
      backend: podman
      item: sag-group-personal
      writable: true
resources: {}
`

func groupedCAOpts(t *testing.T, dir string, gs *fakeGroupStorage, caPem []byte) CreateOptions {
	t.Helper()
	store := newFakeStorage()
	return CreateOptions{
		Name:          "orders",
		Kind:          "fakedb",
		Agents:        []string{"agent-a"},
		TLS:           core.TLSVerifyFull,
		TLSCAPem:      caPem,
		CfgDir:        dir,
		Group:         "personal",
		GroupItem:     "sag-group-personal",
		GroupBackend:  "podman",
		GroupWritable: true,
		GroupStorage:  gs,
		Storage:       store,
		KindLookup:    func(k string) (core.CredentialKind, bool) { return fakeKind{}, k == "fakedb" },
		CheckCred: func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, _ []byte, _ string) error {
			return nil
		},
		ServiceStart: noopServiceStart,
		ContainerRun: fakeContainerRunning,
		StdinReader:  strings.NewReader("my-password\n"),
		IsStdinTerm:  false,
		Stdin:        true,
		Out:          io.Discard,
		Err:          io.Discard,
	}
}

func TestGroupedCreateStoresCA(t *testing.T) {
	t.Run("explicit ca stored in group backend and tls_ca ref written", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, groupedCAYAML)
		gs := newFakeGroupStorage()
		caPem := unitSelfSignedPEM(t)

		opts := groupedCAOpts(t, dir, gs, caPem)
		if err := Create(context.Background(), opts); err != nil {
			t.Fatalf("Create: %v", err)
		}

		caName := secretCAName(instance.Default(), "podman", "orders")
		var found bool
		for _, p := range gs.puts {
			if p.name == caName {
				found = true
				if p.labels["sag.role"] != "tls_ca" {
					t.Errorf("CA secret label sag.role = %q; want tls_ca", p.labels["sag.role"])
				}
				if p.labels["sag.resource"] != "orders" {
					t.Errorf("CA secret label sag.resource = %q; want orders", p.labels["sag.resource"])
				}
			}
		}
		if !found {
			t.Errorf("CA secret %s not stored in group backend; puts: %v", caName, gs.puts)
		}

		yamlData, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
		caRef := backendRefPrefix("podman") + caName
		if !strings.Contains(string(yamlData), "tls_ca: "+caRef) {
			t.Errorf("sag.yaml missing tls_ca ref %q; got:\n%s", caRef, string(yamlData))
		}
		if !strings.Contains(string(yamlData), "connection: secret:sag-group-personal#orders.conn") {
			t.Errorf("sag.yaml missing grouped connection ref; got:\n%s", string(yamlData))
		}
	})

	t.Run("rds host auto-detects roots and stores them", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, groupedCAYAML)
		gs := newFakeGroupStorage()

		store := newFakeStorage()
		opts := CreateOptions{
			Name:          "orders",
			Kind:          "fakedb",
			Agents:        []string{"agent-a"},
			TLS:           core.TLSVerifyFull,
			CfgDir:        dir,
			Group:         "personal",
			GroupItem:     "sag-group-personal",
			GroupBackend:  "podman",
			GroupWritable: true,
			GroupStorage:  gs,
			Storage:       store,
			KindLookup: func(k string) (core.CredentialKind, bool) {
				return fakeKind{notes: core.CredentialNotes{Host: rdsTestHost}}, k == "fakedb"
			},
			CheckCred: func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, _ []byte, _ string) error {
				return nil
			},
			ServiceStart: noopServiceStart,
			ContainerRun: fakeContainerRunning,
			StdinReader:  strings.NewReader("my-password\n"),
			IsStdinTerm:  false,
			Stdin:        true,
			Out:          io.Discard,
			Err:          io.Discard,
		}

		if err := Create(context.Background(), opts); err != nil {
			t.Fatalf("Create: %v", err)
		}

		wantRoots, _ := rdsca.RootsForRegion("eu-west-1", time.Now())
		caName := secretCAName(instance.Default(), "podman", "orders")
		var found bool
		for _, p := range gs.puts {
			if p.name == caName {
				found = true
				_ = bytes.Equal(wantRoots, wantRoots)
			}
		}
		if !found {
			t.Errorf("CA secret %s not stored after RDS auto-detect; puts: %v", caName, gs.puts)
		}

		yamlData, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
		if !strings.Contains(string(yamlData), "tls_ca:") {
			t.Errorf("sag.yaml missing tls_ca after RDS auto-detect; got:\n%s", string(yamlData))
		}
	})

	t.Run("service start failure after ca put deletes ca and removes key", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, groupedCAYAML)
		gs := newFakeGroupStorage()
		if err := gs.InitGroup(context.Background(), "sag-group-personal", map[string]string{"sag.group": "personal"}); err != nil {
			t.Fatalf("InitGroup: %v", err)
		}

		caPem := unitSelfSignedPEM(t)
		var startCalls int
		store := newFakeStorage()

		opts := CreateOptions{
			Name:          "orders",
			Kind:          "fakedb",
			Agents:        []string{"agent-a"},
			TLS:           core.TLSVerifyFull,
			TLSCAPem:      caPem,
			CfgDir:        dir,
			Group:         "personal",
			GroupItem:     "sag-group-personal",
			GroupBackend:  "podman",
			GroupWritable: true,
			GroupStorage:  gs,
			Storage:       store,
			KindLookup:    func(k string) (core.CredentialKind, bool) { return fakeKind{}, k == "fakedb" },
			CheckCred: func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, _ []byte, _ string) error {
				return nil
			},
			ServiceStart: func(_ context.Context, _ io.Writer) error {
				startCalls++
				if startCalls == 1 {
					return errors.New("injected service start failure")
				}
				return nil
			},
			ContainerRun: fakeContainerRunning,
			StdinReader:  strings.NewReader("my-password\n"),
			IsStdinTerm:  false,
			Stdin:        true,
			Out:          io.Discard,
			Err:          io.Discard,
		}

		if err := Create(context.Background(), opts); err == nil {
			t.Fatal("Create: want error, got nil")
		}

		caName := secretCAName(instance.Default(), "podman", "orders")
		var caDeleted bool
		for _, d := range gs.deletes {
			if d == caName {
				caDeleted = true
			}
		}
		if !caDeleted {
			t.Errorf("CA secret %s not deleted after service start failure; deletes: %v", caName, gs.deletes)
		}

		itemBlob := gs.getBlob("sag-group-personal")
		var m map[string]string
		if err := json.Unmarshal(itemBlob, &m); err != nil {
			t.Fatalf("group item JSON: %v", err)
		}
		if _, ok := m["orders.conn"]; ok {
			t.Error("orders.conn still in group item after rollback")
		}

		yamlData, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
		if strings.Contains(string(yamlData), "orders") {
			t.Error("sag.yaml still contains orders after rollback")
		}
	})

	t.Run("ca secret already exists fails validation", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, groupedCAYAML)
		gs := newFakeGroupStorage()

		caName := secretCAName(instance.Default(), "podman", "orders")
		gs.mu.Lock()
		gs.items[caName] = fakeGroupItem{blob: []byte("existing"), token: "t0"}
		gs.mu.Unlock()

		caPem := unitSelfSignedPEM(t)
		opts := groupedCAOpts(t, dir, gs, caPem)

		err := Create(context.Background(), opts)
		if err == nil {
			t.Fatal("Create: want error for existing CA secret, got nil")
		}
		wantSubstr := "secret " + caName + " exists"
		if !strings.Contains(err.Error(), wantSubstr) {
			t.Errorf("error = %q; want it to contain %q", err.Error(), wantSubstr)
		}
	})
}
