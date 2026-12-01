package credential

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const createDepSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
`

const createDepAWSConfig = `[profile testprofile]
sso_start_url = https://create-dep-test.awsapps.com/start
sso_region = us-east-1
sso_account_id = 111111111111
sso_role_name = ReadOnly
`

const createDepStartURL = "https://create-dep-test.awsapps.com/start"

func setupCreateDepHome(t *testing.T) (cfgDir, homeDir string) {
	t.Helper()
	cfgDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(createDepSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	homeDir = t.TempDir()
	awsDir := filepath.Join(homeDir, ".aws")
	if err := os.MkdirAll(awsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(createDepAWSConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(awsDir, "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum([]byte(createDepStartURL))
	fname := hex.EncodeToString(sum[:]) + ".json"
	expiry := time.Now().Add(2 * time.Hour)
	tokenJSON := `{"accessToken":"test-token","expiresAt":"` + expiry.UTC().Format(time.RFC3339) + `","region":"us-east-1","startUrl":"` + createDepStartURL + `"}`
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(tokenJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return
}

func TestCreateDepRestartsServiceWhenContainerRunning(t *testing.T) {
	cfgDir, homeDir := setupCreateDepHome(t)
	backend := newFakeDepStorage()
	started := false

	opts := CreateDepOptions{
		Name:              "new-bastion",
		Target:            "i-0test",
		Region:            "us-east-1",
		Profile:           "testprofile",
		AcceptFailedCheck: true,
		CfgDir:            cfgDir,
		HomeDir:           homeDir,
		Backend:           backend,
		RunSSOLogin: func(_ context.Context, _ string, _ *os.File) error {
			return nil
		},
		ContainerRun: func(_ context.Context) (bool, error) {
			return true, nil
		},
		ServiceStart: func(_ context.Context, _ io.Writer) error {
			started = true
			return nil
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	if err := CreateDep(context.Background(), opts); err != nil {
		t.Fatalf("CreateDep: %v", err)
	}
	if !started {
		t.Fatal("ServiceStart was not called when container is running")
	}
}

func TestCreateDepSkipsRestartWhenContainerStopped(t *testing.T) {
	cfgDir, homeDir := setupCreateDepHome(t)
	backend := newFakeDepStorage()
	started := false

	opts := CreateDepOptions{
		Name:              "new-bastion",
		Target:            "i-0test",
		Region:            "us-east-1",
		Profile:           "testprofile",
		AcceptFailedCheck: true,
		CfgDir:            cfgDir,
		HomeDir:           homeDir,
		Backend:           backend,
		RunSSOLogin: func(_ context.Context, _ string, _ *os.File) error {
			return nil
		},
		ContainerRun: func(_ context.Context) (bool, error) {
			return false, nil
		},
		ServiceStart: func(_ context.Context, _ io.Writer) error {
			started = true
			return nil
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	if err := CreateDep(context.Background(), opts); err != nil {
		t.Fatalf("CreateDep: %v", err)
	}
	if started {
		t.Fatal("ServiceStart was called when container is not running")
	}
}
