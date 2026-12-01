package credential

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/secret"
)

const storageProfileYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    profile: myprofile
resources: {}
`

const storageCredentialsYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-credentials
resources: {}
`

func TestStorageLoginProfile_NoTerminal(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, storageProfileYAML)

	homeDir := t.TempDir()
	awsDir := filepath.Join(homeDir, ".aws")
	if err := os.MkdirAll(awsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	awsConfig := "[profile myprofile]\nsso_start_url = https://example.awsapps.com/start\nsso_region = us-east-1\nsso_account_id = 123456789012\nsso_role_name = ReadOnly\nregion = us-east-1\n"
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(awsConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	store := newFakeStorage()
	opts := StorageLoginOptions{
		CfgDir:  dir,
		HomeDir: homeDir,
		Backend: store,
		Out:     io.Discard,
		Err:     io.Discard,
	}

	err := StorageLoginProfile(context.Background(), nil, opts)
	if !errors.Is(err, ErrStorageNoTerminal) {
		t.Fatalf("want ErrStorageNoTerminal, got %v", err)
	}
}

func TestStorageLoginProfile_NoProfileInConfig(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, storageCredentialsYAML)

	homeDir := t.TempDir()
	store := newFakeStorage()
	opts := StorageLoginOptions{
		CfgDir:  dir,
		HomeDir: homeDir,
		Backend: store,
		Out:     io.Discard,
		Err:     io.Discard,
	}

	err := StorageLoginProfile(context.Background(), nil, opts)
	if err == nil {
		t.Fatal("want error for missing profile, got nil")
	}
}

func TestStorageLoginStatic_WritesSecret(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, storageCredentialsYAML)

	store := newFakeStorage()
	calls := 0
	opts := StorageStaticLoginOptions{
		CfgDir:  dir,
		Backend: store,
		ReadKey: func(label string) (string, error) {
			calls++
			if calls == 1 {
				return "test-key-id", nil
			}
			return "test-secret-key", nil
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	if err := StorageLoginStatic(context.Background(), opts); err != nil {
		t.Fatalf("StorageLoginStatic: %v", err)
	}

	cred, err := store.Load(context.Background(), "sag-aws-credentials")
	if err != nil {
		t.Fatalf("secret not stored: %v", err)
	}
	body := string(cred.Reveal())
	if body == "" {
		t.Fatal("stored secret is empty")
	}
	if store.labels["sag-aws-credentials"]["sag.kind"] != "storage" {
		t.Fatalf("want label sag.kind=storage, got %q", store.labels["sag-aws-credentials"]["sag.kind"])
	}
}

func TestStorageLoginStatic_NoCredentialsInConfig(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, storageProfileYAML)

	store := newFakeStorage()
	opts := StorageStaticLoginOptions{
		CfgDir:  dir,
		Backend: store,
		ReadKey: func(string) (string, error) { return "", nil },
		Out:     io.Discard,
		Err:     io.Discard,
	}

	err := StorageLoginStatic(context.Background(), opts)
	if err == nil {
		t.Fatal("want error for missing credentials config, got nil")
	}
}

func TestWriteStorageSecret_Replace(t *testing.T) {
	store := newFakeStorage()
	ctx := context.Background()

	first := secret.NewCredential("sag-storage-aws.sso", []byte("first"))
	if err := writeStorageSecret(ctx, store, "sag-storage-aws.sso", first, instance.Default()); err != nil {
		t.Fatalf("first write: %v", err)
	}

	second := secret.NewCredential("sag-storage-aws.sso", []byte("second"))
	store.entries["sag-storage-aws.sso"] = first
	store.labels["sag-storage-aws.sso"] = map[string]string{"sag.kind": "storage"}

	store2 := &errExistsStorage{inner: store}
	if err := writeStorageSecret(ctx, store2, "sag-storage-aws.sso", second, instance.Default()); err != nil {
		t.Fatalf("replace write: %v", err)
	}

	cred, err := store.Load(ctx, "sag-storage-aws.sso")
	if err != nil {
		t.Fatalf("load after replace: %v", err)
	}
	if string(cred.Reveal()) != "second" {
		t.Fatalf("want 'second', got %q", string(cred.Reveal()))
	}
}

type errExistsStorage struct {
	inner    *fakeStorage
	putCount int
}

func (s *errExistsStorage) Put(ctx context.Context, name string, value secret.Credential, lbls map[string]string) error {
	s.putCount++
	if s.putCount == 1 {
		return secret.ErrExists
	}
	return s.inner.Put(ctx, name, value, lbls)
}

func (s *errExistsStorage) Delete(ctx context.Context, name string) error {
	return s.inner.Delete(ctx, name)
}

func (s *errExistsStorage) Metadata(ctx context.Context, name string) (secret.Metadata, error) {
	return s.inner.Metadata(ctx, name)
}

func (s *errExistsStorage) Load(ctx context.Context, name string) (secret.Credential, error) {
	return s.inner.Load(ctx, name)
}

func (s *errExistsStorage) List(ctx context.Context, lbls map[string]string) ([]secret.Metadata, error) {
	return s.inner.List(ctx, lbls)
}

func TestStorageLoginProfile_WritesStorageLabel(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, storageProfileYAML)

	homeDir := t.TempDir()
	awsDir := filepath.Join(homeDir, ".aws")
	if err := os.MkdirAll(awsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	awsConfig := "[profile myprofile]\nsso_start_url = https://example.awsapps.com/start\nsso_region = us-east-1\nsso_account_id = 123456789012\nsso_role_name = ReadOnly\nregion = us-east-1\n"
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(awsConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	cacheDir := filepath.Join(homeDir, ".aws", "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tokenJSON := `{"accessToken":"test-access-token","expiresAt":"2099-01-01T00:00:00Z","region":"us-east-1","startUrl":"https://example.awsapps.com/start"}`
	cacheFile := filepath.Join(cacheDir, "e8be5486177c5b5392bd9aa76563515b29358e6e.json")
	if err := os.WriteFile(cacheFile, []byte(tokenJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store := newFakeStorage()
	opts := StorageLoginOptions{
		CfgDir:  dir,
		HomeDir: homeDir,
		Backend: store,
		Out:     io.Discard,
		Err:     io.Discard,
	}

	if err := StorageLoginProfile(context.Background(), nil, opts); err != nil {
		t.Fatalf("StorageLoginProfile: %v", err)
	}

	if _, err := store.Load(context.Background(), "sag-storage-aws.sso"); err != nil {
		t.Fatalf("secret not stored: %v", err)
	}
	if store.labels["sag-storage-aws.sso"]["sag.kind"] != "storage" {
		t.Fatalf("want label sag.kind=storage, got %q", store.labels["sag-storage-aws.sso"]["sag.kind"])
	}
}

func TestStorageLoginStatic_StorageCheckFailureFailsLogin(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, storageCredentialsYAML)

	checkErr := errors.New("storage check failed")
	checks := 0
	opts := StorageStaticLoginOptions{
		CfgDir:       dir,
		Backend:      newFakeStorage(),
		ReadKey:      func(label string) (string, error) { return "test-value", nil },
		ContainerRun: func(context.Context) (bool, error) { return true, nil },
		ServiceStart: func(context.Context, io.Writer) error { return nil },
		StorageCheck: func(context.Context, io.Writer) error {
			checks++
			return checkErr
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	err := StorageLoginStatic(context.Background(), opts)
	if checks != 1 {
		t.Fatalf("storage check calls = %d; want 1", checks)
	}
	if !errors.Is(err, checkErr) {
		t.Fatalf("StorageLoginStatic = %v; want the storage check error", err)
	}
}

func TestStorageLoginProfile_UsesInstanceSecretName(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, storageProfileYAML+"instance:\n  name: sag-e2e\n")

	homeDir := t.TempDir()
	awsDir := filepath.Join(homeDir, ".aws")
	if err := os.MkdirAll(awsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	awsConfig := "[profile myprofile]\nsso_start_url = https://example.awsapps.com/start\nsso_region = us-east-1\nsso_account_id = 123456789012\nsso_role_name = ReadOnly\nregion = us-east-1\n"
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(awsConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	cacheDir := filepath.Join(homeDir, ".aws", "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tokenJSON := `{"accessToken":"test-access-token","expiresAt":"2099-01-01T00:00:00Z","region":"us-east-1","startUrl":"https://example.awsapps.com/start"}`
	cacheFile := filepath.Join(cacheDir, "e8be5486177c5b5392bd9aa76563515b29358e6e.json")
	if err := os.WriteFile(cacheFile, []byte(tokenJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store := newFakeStorage()
	opts := StorageLoginOptions{
		CfgDir:  dir,
		HomeDir: homeDir,
		Backend: store,
		Out:     io.Discard,
		Err:     io.Discard,
	}

	if err := StorageLoginProfile(context.Background(), nil, opts); err != nil {
		t.Fatalf("StorageLoginProfile: %v", err)
	}
	if _, err := store.Load(context.Background(), "sag-e2e-storage-aws.sso"); err != nil {
		t.Fatalf("load sag-e2e-storage-aws.sso: %v", err)
	}
	if _, err := store.Load(context.Background(), "sag-storage-aws.sso"); err == nil {
		t.Fatal("sag-storage-aws.sso written; the live instance secret must stay unchanged")
	}
	if got := store.labels["sag-e2e-storage-aws.sso"]["sag.instance"]; got != "sag-e2e" {
		t.Fatalf("label sag.instance = %q; want sag-e2e", got)
	}
}
