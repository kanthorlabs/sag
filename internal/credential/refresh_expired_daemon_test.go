package credential

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/secret"
)

const (
	depStatusSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0000000000000000
    region: us-east-1
    profile: myprofile
`
	depStatusAWSConfig = `[profile myprofile]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = ReadOnly
`
	depStatusStartURL = "https://example.awsapps.com/start"
)

func setupDepStatusHome(t *testing.T, tokenExpiry time.Time) (cfgDir, homeDir string) {
	t.Helper()
	cfgDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(depStatusSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	homeDir = t.TempDir()
	awsDir := filepath.Join(homeDir, ".aws")
	if err := os.MkdirAll(awsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(depStatusAWSConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	cacheDir := filepath.Join(awsDir, "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sum := sha1.Sum([]byte(depStatusStartURL))
	fname := hex.EncodeToString(sum[:]) + ".json"
	token := `{"accessToken":"tok","expiresAt":"` + tokenExpiry.UTC().Format(time.RFC3339) + `","region":"us-east-1","startUrl":"` + depStatusStartURL + `"}`
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfgDir, homeDir
}

type fakeDepStorage struct {
	data map[string][]byte
}

func newFakeDepStorage() *fakeDepStorage {
	return &fakeDepStorage{data: map[string][]byte{}}
}

func (f *fakeDepStorage) Put(_ context.Context, name string, cred secret.Credential, _ map[string]string) error {
	if _, exists := f.data[name]; exists {
		return secret.ErrExists
	}
	f.data[name] = cred.Reveal()
	return nil
}

func (f *fakeDepStorage) Delete(_ context.Context, name string) error {
	delete(f.data, name)
	return nil
}

func (f *fakeDepStorage) Load(_ context.Context, name string) (secret.Credential, error) {
	v, ok := f.data[name]
	if !ok {
		return secret.Credential{}, secret.ErrNotFound
	}
	return secret.NewCredential(name, v), nil
}

func (f *fakeDepStorage) Metadata(_ context.Context, name string) (secret.Metadata, error) {
	if _, ok := f.data[name]; !ok {
		return secret.Metadata{}, secret.ErrNotFound
	}
	return secret.Metadata{Name: name}, nil
}

func (f *fakeDepStorage) List(_ context.Context, _ map[string]string) ([]secret.Metadata, error) {
	var ms []secret.Metadata
	for k := range f.data {
		ms = append(ms, secret.Metadata{Name: k})
	}
	return ms, nil
}

func allReadyDaemonStatus(deps ...string) func(context.Context) (*DaemonStatusResult, error) {
	entries := make([]DepStatusEntry, len(deps))
	for i, name := range deps {
		entries[i] = DepStatusEntry{Name: name, State: "ready"}
	}
	return func(_ context.Context) (*DaemonStatusResult, error) {
		return &DaemonStatusResult{OK: true, Dependencies: entries}, nil
	}
}

func loginRequiredDaemonStatus(dep string) func(context.Context) (*DaemonStatusResult, error) {
	return func(_ context.Context) (*DaemonStatusResult, error) {
		return &DaemonStatusResult{OK: true, Dependencies: []DepStatusEntry{
			{Name: dep, State: "login_required"},
		}}, nil
	}
}

func failingDaemonStatus() func(context.Context) (*DaemonStatusResult, error) {
	return func(_ context.Context) (*DaemonStatusResult, error) {
		return nil, errors.New("status call failed")
	}
}

func TestRefreshExpiredDaemonStatusAllReady(t *testing.T) {
	cfgDir, homeDir := setupDepStatusHome(t, time.Now().Add(2*time.Hour))

	loginCount := 0
	reloadCount := 0
	store := newFakeDepStorage()

	opts := RefreshExpiredOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		Quiet:   true,
		RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
			loginCount++
			return nil
		},
		DepReloadFn: func(_ context.Context, _ string, _ []byte) error {
			reloadCount++
			return nil
		},
		DaemonStatusFn: allReadyDaemonStatus("dep-a"),
		Out:            os.Stdout,
		Err:            os.Stderr,
	}

	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if loginCount != 0 {
		t.Errorf("login called %d times; want 0 (all deps ready)", loginCount)
	}
	if reloadCount != 0 {
		t.Errorf("reload called %d times; want 0 (no work needed)", reloadCount)
	}
	if len(store.data) != 0 {
		t.Errorf("secrets written = %d; want 0", len(store.data))
	}
}

func TestRefreshExpiredDaemonStatusLoginRequiredFreshToken(t *testing.T) {
	cfgDir, homeDir := setupDepStatusHome(t, time.Now().Add(2*time.Hour))

	loginCount := 0
	reloadCount := 0
	store := newFakeDepStorage()

	opts := RefreshExpiredOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		Quiet:   true,
		RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
			loginCount++
			return nil
		},
		DepReloadFn: func(_ context.Context, _ string, _ []byte) error {
			reloadCount++
			return nil
		},
		DaemonStatusFn: loginRequiredDaemonStatus("dep-a"),
		Out:            os.Stdout,
		Err:            os.Stderr,
	}

	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if loginCount != 0 {
		t.Errorf("login called %d times; want 0 (token fresh > 60 min)", loginCount)
	}
	if reloadCount != 1 {
		t.Errorf("reload called %d times; want 1", reloadCount)
	}
	if len(store.data) == 0 {
		t.Error("secret not written; want one secret written")
	}
}

func TestRefreshExpiredDaemonStatusLoginRequiredExpiredToken(t *testing.T) {
	cfgDir, homeDir := setupDepStatusHome(t, time.Now().Add(-time.Hour))

	loginCount := 0
	reloadCount := 0
	store := newFakeDepStorage()

	opts := RefreshExpiredOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		Quiet:   true,
		RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
			loginCount++
			sum := sha1.Sum([]byte(depStatusStartURL))
			fname := hex.EncodeToString(sum[:]) + ".json"
			freshToken := `{"accessToken":"tok2","expiresAt":"` + time.Now().Add(2*time.Hour).UTC().Format(time.RFC3339) + `","region":"us-east-1","startUrl":"` + depStatusStartURL + `"}`
			cacheDir := filepath.Join(homeDir, ".aws", "sso", "cache")
			return os.WriteFile(filepath.Join(cacheDir, fname), []byte(freshToken), 0o600)
		},
		DepReloadFn: func(_ context.Context, _ string, _ []byte) error {
			reloadCount++
			return nil
		},
		DaemonStatusFn: loginRequiredDaemonStatus("dep-a"),
		Out:            os.Stdout,
		Err:            os.Stderr,
	}

	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if loginCount != 1 {
		t.Errorf("login called %d times; want 1", loginCount)
	}
	if reloadCount != 1 {
		t.Errorf("reload called %d times; want 1", reloadCount)
	}
	if len(store.data) == 0 {
		t.Error("secret not written; want one secret written")
	}
}

func TestRefreshExpiredDaemonStatusFailFallsBack(t *testing.T) {
	cfgDir, homeDir := setupDepStatusHome(t, time.Now().Add(2*time.Hour))

	loginCount := 0
	store := newFakeDepStorage()

	opts := RefreshExpiredOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		Quiet:   true,
		RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
			loginCount++
			return nil
		},
		DaemonStatusFn: failingDaemonStatus(),
		Out:            os.Stdout,
		Err:            os.Stderr,
	}

	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if loginCount != 0 {
		t.Errorf("login called %d times; want 0 (token fresh, fallback to token check)", loginCount)
	}
}

func TestRefreshExpiredQuietNeverExitsTwo(t *testing.T) {
	cfgDir, homeDir := setupDepStatusHome(t, time.Now().Add(-time.Hour))

	opts := RefreshExpiredOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: newFakeDepStorage(),
		Quiet:   true,
		RunLogin: func(_ context.Context, _ []string, tty *os.File) error {
			return fmt.Errorf("login failed")
		},
		DaemonStatusFn: failingDaemonStatus(),
		Out:            os.Stdout,
		Err:            os.Stderr,
	}

	err := RefreshExpired(context.Background(), nil, opts)
	if err == nil {
		t.Fatal("expected error from login failure")
	}
	if !strings.HasPrefix(err.Error(), "refuse") {
		t.Errorf("error = %q; want it to start with 'refuse' (maps to exit 3, never 2)", err.Error())
	}
}
