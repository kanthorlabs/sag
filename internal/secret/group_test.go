package secret_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/secret"
)

type fakeGroupStorage struct {
	mu      sync.Mutex
	items   map[string]fakeGroupItem
	initErr error
}

type fakeGroupItem struct {
	blob   []byte
	token  string
	labels map[string]string
}

func (f *fakeGroupStorage) Put(_ context.Context, _ string, _ secret.Credential, _ map[string]string) error {
	return nil
}
func (f *fakeGroupStorage) Load(_ context.Context, _ string) (secret.Credential, error) {
	return secret.Credential{}, nil
}
func (f *fakeGroupStorage) Delete(_ context.Context, _ string) error { return nil }
func (f *fakeGroupStorage) Metadata(_ context.Context, _ string) (secret.Metadata, error) {
	return secret.Metadata{}, nil
}
func (f *fakeGroupStorage) List(_ context.Context, _ map[string]string) ([]secret.Metadata, error) {
	return nil, nil
}

func (f *fakeGroupStorage) InitGroup(_ context.Context, item string, labels map[string]string) error {
	if f.initErr != nil {
		return f.initErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.items == nil {
		f.items = map[string]fakeGroupItem{}
	}
	if _, ok := f.items[item]; !ok {
		f.items[item] = fakeGroupItem{blob: []byte("{}"), token: "t0", labels: copyLabels(labels)}
	}
	return nil
}

func (f *fakeGroupStorage) ReadGroup(_ context.Context, item string) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[item]
	if !ok {
		return nil, "", secret.ErrNotFound
	}
	blob := make([]byte, len(it.blob))
	copy(blob, it.blob)
	return blob, it.token, nil
}

func (f *fakeGroupStorage) WriteGroup(_ context.Context, item, token string, blob []byte, labels map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[item]
	if !ok {
		return secret.ErrNotFound
	}
	if it.token != token {
		return secret.ErrConflict
	}
	newBlob := make([]byte, len(blob))
	copy(newBlob, blob)
	newToken := fmt.Sprintf("t%d", time.Now().UnixNano())
	newLabels := it.labels
	if labels != nil {
		newLabels = copyLabels(labels)
	}
	f.items[item] = fakeGroupItem{blob: newBlob, token: newToken, labels: newLabels}
	return nil
}

func copyLabels(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func TestGroupEditorAddRemove(t *testing.T) {
	ctx := context.Background()
	store := &fakeGroupStorage{}
	ed := secret.NewGroupEditor(store, "personal")

	item := "sag-group-personal"
	val := secret.NewCredential("orders.conn", []byte("postgres://localhost/orders"))

	if err := ed.AddKey(ctx, item, "orders.conn", val); err != nil {
		t.Fatalf("AddKey absent: %v", err)
	}

	it := store.items[item]
	var m map[string]string
	if err := json.Unmarshal(it.blob, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := m["orders.conn"]; !ok {
		t.Fatal("orders.conn not in group")
	}
	if it.labels["sag.group"] != "personal" {
		t.Errorf("label sag.group = %q, want personal", it.labels["sag.group"])
	}

	val2 := secret.NewCredential("orders.conn", []byte("postgres://localhost/orders"))
	tokenBefore := store.items[item].token
	if err := ed.AddKey(ctx, item, "orders.conn", val2); !errors.Is(err, secret.ErrExists) {
		t.Fatalf("duplicate AddKey: want ErrExists, got %v", err)
	}
	if store.items[item].token != tokenBefore {
		t.Fatal("second AddKey must not write")
	}

	if err := ed.RemoveKey(ctx, item, "orders.conn"); err != nil {
		t.Fatalf("RemoveKey last key: %v", err)
	}
	var m2 map[string]string
	if err := json.Unmarshal(store.items[item].blob, &m2); err != nil {
		t.Fatalf("unmarshal after remove: %v", err)
	}
	if len(m2) != 0 {
		t.Errorf("after RemoveKey last: want empty map, got %v", m2)
	}
	if _, ok := store.items[item]; !ok {
		t.Fatal("item must still exist after removing last key")
	}

	tokenBefore2 := store.items[item].token
	if err := ed.RemoveKey(ctx, item, "orders.conn"); err != nil {
		t.Fatalf("RemoveKey absent key: %v", err)
	}
	if store.items[item].token != tokenBefore2 {
		t.Fatal("RemoveKey absent key must not write")
	}
}

func TestGroupEditorSizeLimit(t *testing.T) {
	ctx := context.Background()

	t.Run("over_limit", func(t *testing.T) {
		store := &fakeGroupStorage{}
		ed := secret.NewGroupEditor(store, "biggroup")
		item := "sag-group-biggroup"
		store.InitGroup(ctx, item, map[string]string{"sag.group": "biggroup"})
		initToken := store.items[item].token

		cred := secret.NewCredential("k", []byte(strings.Repeat("x", 65529)))
		err := ed.AddKey(ctx, item, "k", cred)
		if err == nil {
			t.Fatal("want size error, got nil")
		}
		if !strings.Contains(err.Error(), "would exceed 64 KiB") {
			t.Errorf("error = %q, want 64 KiB message", err)
		}
		if store.items[item].token != initToken {
			t.Fatal("WriteGroup must not be called on size error")
		}
	})

	t.Run("exactly_at_limit", func(t *testing.T) {
		store := &fakeGroupStorage{}
		ed := secret.NewGroupEditor(store, "biggroup")
		item := "sag-group-biggroup"
		store.InitGroup(ctx, item, map[string]string{"sag.group": "biggroup"})
		initToken := store.items[item].token

		val := strings.Repeat("x", 65528)
		expectedJSON := `{"k":"` + val + `"}`
		if len(expectedJSON) != 65536 {
			t.Fatalf("fixture wrong: expected JSON = %d bytes, want 65536", len(expectedJSON))
		}

		cred := secret.NewCredential("k", []byte(val))
		if err := ed.AddKey(ctx, item, "k", cred); err != nil {
			t.Fatalf("AddKey at 65536 bytes: %v", err)
		}
		if store.items[item].token == initToken {
			t.Fatal("WriteGroup must be called at exactly 65536 bytes")
		}
		blob, _, _ := store.ReadGroup(ctx, item)
		if len(blob) != 65536 {
			t.Errorf("written blob = %d bytes, want 65536", len(blob))
		}
	})
}

func TestGroupEditorInvalidJSON(t *testing.T) {
	ctx := context.Background()

	for _, bad := range [][]byte{[]byte("[1]"), []byte(`{"a":1}`), []byte("not json")} {
		store := &fakeGroupStorage{
			items: map[string]fakeGroupItem{
				"sag-group-test": {blob: bad, token: "t0", labels: map[string]string{"sag.group": "test"}},
			},
		}
		ed := secret.NewGroupEditor(store, "test")
		cred := secret.NewCredential("k", []byte("v"))
		err := ed.AddKey(ctx, "sag-group-test", "k", cred)
		if err == nil {
			t.Fatalf("want error for %q, got nil", bad)
		}
		want := "group item sag-group-test: invalid JSON"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want substring %q", err, want)
		}
	}
}

func TestGroupEditorConflictRetry(t *testing.T) {
	ctx := context.Background()

	store := &fakeGroupStorage{
		items: map[string]fakeGroupItem{
			"sag-group-retry": {blob: []byte("{}"), token: "t0", labels: map[string]string{"sag.group": "retry"}},
		},
	}

	var writeCount int32
	wstore := &wrappedGroupStorage{
		inner: store,
		writeFn: func(ctx context.Context, item, token string, blob []byte, labels map[string]string) error {
			n := atomic.AddInt32(&writeCount, 1)
			if n <= 2 {
				return secret.ErrConflict
			}
			return store.WriteGroup(ctx, item, token, blob, labels)
		},
	}

	for _, randFn := range []struct {
		name string
		fn   func(int64) int64
	}{
		{"min", func(n int64) int64 { return 0 }},
		{"max", func(n int64) int64 { return n - 1 }},
	} {
		atomic.StoreInt32(&writeCount, 0)
		store.items["sag-group-retry"] = fakeGroupItem{blob: []byte("{}"), token: "t0", labels: map[string]string{"sag.group": "retry"}}
		wstore.writeFn = func(ctx context.Context, item, token string, blob []byte, labels map[string]string) error {
			n := atomic.AddInt32(&writeCount, 1)
			if n <= 2 {
				return secret.ErrConflict
			}
			return store.WriteGroup(ctx, item, token, blob, labels)
		}

		var sleepCalls []time.Duration
		ed := secret.NewGroupEditor(wstore, "retry")
		ed.Sleep = func(d time.Duration) { sleepCalls = append(sleepCalls, d) }
		ed.RandN = randFn.fn

		cred := secret.NewCredential("k", []byte("v"))
		if err := ed.AddKey(ctx, "sag-group-retry", "k", cred); err != nil {
			t.Fatalf("%s: AddKey with 2 conflicts: %v", randFn.name, err)
		}
		if len(sleepCalls) != 2 {
			t.Errorf("%s: sleep calls = %d, want 2", randFn.name, len(sleepCalls))
		}
		if int(atomic.LoadInt32(&writeCount)) != 3 {
			t.Errorf("%s: write count = %d, want 3", randFn.name, atomic.LoadInt32(&writeCount))
		}
		expectedBases := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}
		for i, got := range sleepCalls {
			base := expectedBases[i]
			lo, hi := base/2, base
			if got < lo || got > hi {
				t.Errorf("%s: sleep[%d] = %v; want [%v, %v]", randFn.name, i, got, lo, hi)
			}
		}
	}

	atomic.StoreInt32(&writeCount, 0)
	wstore.writeFn = func(_ context.Context, _, _ string, _ []byte, _ map[string]string) error {
		atomic.AddInt32(&writeCount, 1)
		return secret.ErrConflict
	}
	store.items["sag-group-retry"] = fakeGroupItem{blob: []byte("{}"), token: "t0", labels: map[string]string{"sag.group": "retry"}}

	ed2 := secret.NewGroupEditor(wstore, "retry")
	ed2.Sleep = func(time.Duration) {}
	ed2.RandN = func(n int64) int64 { return 0 }

	cred2 := secret.NewCredential("k2", []byte("v2"))
	err := ed2.AddKey(ctx, "sag-group-retry", "k2", cred2)
	if err == nil || !strings.Contains(err.Error(), "concurrent update; try again") {
		t.Errorf("always-conflict: want 'concurrent update; try again', got %v", err)
	}
	if int(atomic.LoadInt32(&writeCount)) != 5 {
		t.Errorf("always-conflict write count = %d, want 5", atomic.LoadInt32(&writeCount))
	}
}

type wrappedGroupStorage struct {
	inner   *fakeGroupStorage
	writeFn func(context.Context, string, string, []byte, map[string]string) error
}

func (w *wrappedGroupStorage) Put(ctx context.Context, name string, v secret.Credential, labels map[string]string) error {
	return w.inner.Put(ctx, name, v, labels)
}
func (w *wrappedGroupStorage) Load(ctx context.Context, name string) (secret.Credential, error) {
	return w.inner.Load(ctx, name)
}
func (w *wrappedGroupStorage) Delete(ctx context.Context, name string) error {
	return w.inner.Delete(ctx, name)
}
func (w *wrappedGroupStorage) Metadata(ctx context.Context, name string) (secret.Metadata, error) {
	return w.inner.Metadata(ctx, name)
}
func (w *wrappedGroupStorage) List(ctx context.Context, sel map[string]string) ([]secret.Metadata, error) {
	return w.inner.List(ctx, sel)
}
func (w *wrappedGroupStorage) InitGroup(ctx context.Context, item string, labels map[string]string) error {
	return w.inner.InitGroup(ctx, item, labels)
}
func (w *wrappedGroupStorage) ReadGroup(ctx context.Context, item string) ([]byte, string, error) {
	return w.inner.ReadGroup(ctx, item)
}
func (w *wrappedGroupStorage) WriteGroup(ctx context.Context, item, token string, blob []byte, labels map[string]string) error {
	if w.writeFn != nil {
		return w.writeFn(ctx, item, token, blob, labels)
	}
	return w.inner.WriteGroup(ctx, item, token, blob, labels)
}

func TestGroupEditorConcurrentWriters(t *testing.T) {
	ctx := context.Background()
	store := &fakeGroupStorage{}
	ed := secret.NewGroupEditor(store, "shared")
	item := "sag-group-shared"

	store.InitGroup(ctx, item, map[string]string{"sag.group": "shared"})

	const n = 5
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("worker%d.conn", i)
			cred := secret.NewCredential(key, []byte(fmt.Sprintf("v%d", i)))
			errs[i] = ed.AddKey(ctx, item, key, cred)
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("worker %d: %v", i, err)
		}
	}

	blob, _, _ := store.ReadGroup(ctx, item)
	var m map[string]string
	if err := json.Unmarshal(blob, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(m) != n {
		t.Errorf("want %d keys, got %d: %v", n, len(m), m)
	}
}
