package cli

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
)

const refreshExpiredSAGYAML = `version: 1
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

const refreshExpiredAWSConfig = `[profile myprofile]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = ReadOnly
`

const refreshExpiredStartURL = "https://example.awsapps.com/start"

func ssoTokenCacheFile(startURL string) string {
	sum := sha1.Sum([]byte(startURL))
	return hex.EncodeToString(sum[:]) + ".json"
}

func setupRefreshExpiredHome(t *testing.T, tokenExpiry time.Time) string {
	t.Helper()
	homeDir := t.TempDir()
	awsDir := writeAWSConfig(t, homeDir, refreshExpiredAWSConfig)
	cacheDir := filepath.Join(awsDir, "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatalf("mkdir cache: %v", err)
	}
	token := `{"accessToken":"tok","expiresAt":"` + tokenExpiry.UTC().Format(time.RFC3339) + `","region":"us-east-1","startUrl":"` + refreshExpiredStartURL + `"}`
	fname := ssoTokenCacheFile(refreshExpiredStartURL)
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(token), 0o600); err != nil {
		t.Fatalf("write token cache: %v", err)
	}
	return homeDir
}

func withFakeRunnerCfgDir(t *testing.T, dir string) {
	t.Helper()
	oldLock, oldNoLock := buildCfgFn, buildCfgNoLockFn
	build := func() (service.Config, func(), error) {
		return service.Config{CfgDir: dir, Podman: podman.Runner{Path: "/usr/bin/false"}}, func() {}, nil
	}
	buildCfgFn, buildCfgNoLockFn = build, build
	t.Cleanup(func() { buildCfgFn, buildCfgNoLockFn = oldLock, oldNoLock })
}

func TestRefreshExpiredQuiet(t *testing.T) {
	t.Run("valid_token_no_stdout", func(t *testing.T) {
		cfgDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(refreshExpiredSAGYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		withFakeRunnerCfgDir(t, cfgDir)

		homeDir := setupRefreshExpiredHome(t, time.Now().Add(2*time.Hour))
		old := userHomeDir
		userHomeDir = func() (string, error) { return homeDir, nil }
		t.Cleanup(func() { userHomeDir = old })

		var outBuf, errBuf bytes.Buffer
		std := IO{Out: &outBuf, Err: &errBuf}
		code := callDependencyRefresh([]string{"--expired", "--quiet"}, std)
		if code != ExitOK {
			t.Fatalf("want ExitOK, got %d (err: %s)", code, errBuf.String())
		}
		if outBuf.Len() != 0 {
			t.Errorf("stdout must be empty with --quiet; got: %q", outBuf.String())
		}
	})

	t.Run("expired_no_tty_exit3_no_stdout", func(t *testing.T) {
		cfgDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(refreshExpiredSAGYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		withFakeRunnerCfgDir(t, cfgDir)

		homeDir := setupRefreshExpiredHome(t, time.Now().Add(-time.Hour))
		old := userHomeDir
		userHomeDir = func() (string, error) { return homeDir, nil }
		t.Cleanup(func() { userHomeDir = old })

		oldOpenTTY := openTTY
		openTTY = func() (*os.File, error) { return nil, os.ErrNotExist }
		t.Cleanup(func() { openTTY = oldOpenTTY })

		fakeAWSDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(fakeAWSDir, "aws"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", fakeAWSDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		var outBuf, errBuf bytes.Buffer
		std := IO{Out: &outBuf, Err: &errBuf}
		code := callDependencyRefresh([]string{"--expired", "--quiet"}, std)
		if code != ExitRefusal {
			t.Fatalf("want ExitRefusal (3), got %d (stdout=%q stderr=%q)", code, outBuf.String(), errBuf.String())
		}
		if outBuf.Len() != 0 {
			t.Errorf("stdout must be empty with --quiet even on failure; got: %q", outBuf.String())
		}
		if !strings.Contains(errBuf.String(), "refuse") {
			t.Errorf("stderr must contain 'refuse'; got: %q", errBuf.String())
		}
	})
}
