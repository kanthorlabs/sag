package credential

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/secret"
)

type refreshStorage struct {
	puts []string
}

func (s *refreshStorage) Put(_ context.Context, name string, _ secret.Credential, _ map[string]string) error {
	s.puts = append(s.puts, name)
	return nil
}

func (s *refreshStorage) Load(_ context.Context, _ string) (secret.Credential, error) {
	return secret.Credential{}, secret.ErrNotFound
}

func (s *refreshStorage) Delete(_ context.Context, _ string) error { return nil }

func (s *refreshStorage) Metadata(_ context.Context, _ string) (secret.Metadata, error) {
	return secret.Metadata{}, secret.ErrNotFound
}

func (s *refreshStorage) List(_ context.Context, _ map[string]string) ([]secret.Metadata, error) {
	return nil, nil
}

const refreshSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  bastion:
    kind: aws-ssm
    target: i-0abc123
    region: us-east-1
    profile: test
`

const awsConfigContent = `[profile test]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = ReadOnly
`

const startUrl = "https://example.awsapps.com/start"

func cacheFileName(startUrl string) string {
	sum := sha1.Sum([]byte(startUrl))
	return hex.EncodeToString(sum[:]) + ".json"
}

func setupRefreshHome(t *testing.T, tokenExpiry time.Time) (homeDir string) {
	t.Helper()
	homeDir = t.TempDir()

	awsConfigDir := filepath.Join(homeDir, ".aws")
	cacheDir := filepath.Join(awsConfigDir, "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(awsConfigDir, "config"), []byte(awsConfigContent), 0o600); err != nil {
		t.Fatal(err)
	}

	cacheData := fmt.Sprintf(
		`{"accessToken":"tok-abc","expiresAt":%q,"region":"us-east-1","startUrl":%q}`,
		tokenExpiry.UTC().Format(time.RFC3339),
		startUrl,
	)
	fname := cacheFileName(startUrl)
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(cacheData), 0o600); err != nil {
		t.Fatal(err)
	}
	return
}

func TestDPAC27_RefreshDepHappyPath(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, refreshSAGYAML)

	homeDir := setupRefreshHome(t, time.Now().Add(time.Hour))

	store := &refreshStorage{}
	var outBuf strings.Builder
	opts := RefreshDepOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		ServiceRestart: func(_ context.Context, _ io.Writer) error {
			return nil
		},
		Out: &outBuf,
		Err: io.Discard,
	}

	if err := RefreshDependency(context.Background(), "bastion", nil, opts); err != nil {
		t.Fatalf("RefreshDependency: %v", err)
	}

	out := outBuf.String()
	if !strings.Contains(out, "ok dependency bastion secret sag-dep-bastion.sso") {
		t.Errorf("output missing dependency line; got: %q", out)
	}
	if !strings.Contains(out, "ok sag restart") {
		t.Errorf("output missing restart line; got: %q", out)
	}
	if strings.Contains(out, "tok-abc") {
		t.Errorf("stdout must not contain the access token value; got: %q", out)
	}

	found := false
	for _, name := range store.puts {
		if name == "sag-dep-bastion.sso" {
			found = true
		}
	}
	if !found {
		t.Errorf("Backend.Put not called with sag-dep-bastion.sso; puts = %v", store.puts)
	}
}

func TestDPAC27_RefreshDepPutSecretContents(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, refreshSAGYAML)

	homeDir := setupRefreshHome(t, time.Now().Add(time.Hour))

	var putCred secret.Credential
	store := &captureStorage{}
	opts := RefreshDepOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		ServiceRestart: func(_ context.Context, _ io.Writer) error {
			return nil
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	if err := RefreshDependency(context.Background(), "bastion", nil, opts); err != nil {
		t.Fatalf("RefreshDependency: %v", err)
	}

	putCred = store.cred
	var parsed map[string]any
	if err := json.Unmarshal(putCred.Reveal(), &parsed); err != nil {
		t.Fatalf("secret value not valid JSON: %v", err)
	}
	if parsed["accessToken"] != "tok-abc" {
		t.Errorf("secret accessToken = %v; want tok-abc", parsed["accessToken"])
	}
}

type captureStorage struct {
	name string
	cred secret.Credential
}

func (s *captureStorage) Put(_ context.Context, name string, cred secret.Credential, _ map[string]string) error {
	s.name = name
	s.cred = cred
	return nil
}
func (s *captureStorage) Load(_ context.Context, _ string) (secret.Credential, error) {
	return secret.Credential{}, secret.ErrNotFound
}
func (s *captureStorage) Delete(_ context.Context, _ string) error { return nil }
func (s *captureStorage) Metadata(_ context.Context, _ string) (secret.Metadata, error) {
	return secret.Metadata{}, secret.ErrNotFound
}
func (s *captureStorage) List(_ context.Context, _ map[string]string) ([]secret.Metadata, error) {
	return nil, nil
}

func TestDPAC27_RefreshDepNoTerminal(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, refreshSAGYAML)

	homeDir := setupRefreshHome(t, time.Now().Add(-time.Hour))

	store := &refreshStorage{}
	opts := RefreshDepOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		Out:     io.Discard,
		Err:     io.Discard,
	}

	err := RefreshDependency(context.Background(), "bastion", nil, opts)
	if err == nil {
		t.Fatal("RefreshDependency must return error when token is expired and no tty")
	}
	if !strings.HasPrefix(err.Error(), "refuse") {
		t.Fatalf("error must start with 'refuse'; got: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "bastion") {
		t.Fatalf("error must contain dep name 'bastion'; got: %q", err.Error())
	}
	if len(store.puts) != 0 {
		t.Errorf("Backend.Put called despite no terminal: %v", store.puts)
	}
}

func TestDPAC27_SSOSessionProfileForm(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, refreshSAGYAML)

	homeDir := t.TempDir()
	awsConfigDir := filepath.Join(homeDir, ".aws")
	cacheDir := filepath.Join(awsConfigDir, "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	ssoSessionName := "prod-sso"
	ssoConfigContent := `[profile test]
sso_session = prod-sso
sso_account_id = 123456789012
sso_role_name = ReadOnly

[sso-session prod-sso]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
`
	if err := os.WriteFile(filepath.Join(awsConfigDir, "config"), []byte(ssoConfigContent), 0o600); err != nil {
		t.Fatal(err)
	}

	cacheData := fmt.Sprintf(
		`{"accessToken":"tok-sso-session","expiresAt":%q,"region":"us-east-1","sso_session":%q}`,
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		ssoSessionName,
	)
	fname := cacheFileName(ssoSessionName)
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(cacheData), 0o600); err != nil {
		t.Fatal(err)
	}

	store := &refreshStorage{}
	opts := RefreshDepOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		ServiceRestart: func(_ context.Context, _ io.Writer) error {
			return nil
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	if err := RefreshDependency(context.Background(), "bastion", nil, opts); err != nil {
		t.Fatalf("RefreshDependency with sso_session profile: %v", err)
	}

	found := false
	for _, name := range store.puts {
		if name == "sag-dep-bastion.sso" {
			found = true
		}
	}
	if !found {
		t.Errorf("Backend.Put not called with sag-dep-bastion.sso; puts = %v", store.puts)
	}
}
