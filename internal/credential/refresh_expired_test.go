package credential

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const expiredSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0000000000000000
    region: us-east-1
    profile: myprofile
  dep-b:
    kind: aws-ssm
    target: i-0000000000000000
    region: us-east-1
    profile: myprofile
`

const expiredAWSConfig = `[profile myprofile]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = ReadOnly
`

const expiredStartURL = "https://example.awsapps.com/start"

func setupExpiredHome(t *testing.T, tokenExpiry time.Time) string {
	t.Helper()
	homeDir := t.TempDir()

	awsDir := filepath.Join(homeDir, ".aws")
	cacheDir := filepath.Join(awsDir, "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(expiredAWSConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	cacheData := fmt.Sprintf(
		`{"accessToken":"tok-exp","expiresAt":%q,"region":"us-east-1","startUrl":%q}`,
		tokenExpiry.UTC().Format(time.RFC3339),
		expiredStartURL,
	)
	fname := cacheFileName(expiredStartURL)
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(cacheData), 0o600); err != nil {
		t.Fatal(err)
	}
	return homeDir
}

func writeExpiredToken(t *testing.T, homeDir string, expiry time.Time) {
	t.Helper()
	cacheDir := filepath.Join(homeDir, ".aws", "sso", "cache")
	cacheData := fmt.Sprintf(
		`{"accessToken":"tok-fresh","expiresAt":%q,"region":"us-east-1","startUrl":%q}`,
		expiry.UTC().Format(time.RFC3339),
		expiredStartURL,
	)
	fname := cacheFileName(expiredStartURL)
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(cacheData), 0o600); err != nil {
		t.Fatal(err)
	}
}

type expiredStorage struct {
	mu   sync.Mutex
	puts []string
}

func (s *expiredStorage) Put(_ context.Context, name string, _ interface{ Reveal() []byte }, _ map[string]string) error {
	s.mu.Lock()
	s.puts = append(s.puts, name)
	s.mu.Unlock()
	return nil
}

func (s *expiredStorage) Delete(_ context.Context, _ string) error { return nil }

func (s *expiredStorage) Load(_ context.Context, _ string) (interface{ Reveal() []byte }, error) {
	return nil, nil
}

func TestRefreshExpiredGroupsByProfile(t *testing.T) {
	t.Run("valid_token_no_login", func(t *testing.T) {
		cfgDir := t.TempDir()
		writeSAGYAML(t, cfgDir, expiredSAGYAML)
		homeDir := setupExpiredHome(t, time.Now().Add(2*time.Hour))

		loginCalled := false
		store := &refreshStorage{}
		opts := RefreshExpiredOptions{
			CfgDir:  cfgDir,
			HomeDir: homeDir,
			Backend: store,
			RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
				loginCalled = true
				return nil
			},
			Out: io.Discard,
			Err: io.Discard,
		}

		if err := RefreshExpired(context.Background(), nil, opts); err != nil {
			t.Fatalf("RefreshExpired: %v", err)
		}
		if loginCalled {
			t.Error("login command called when token is not expired")
		}
		if len(store.puts) != 0 {
			t.Errorf("Backend.Put called unexpectedly: %v", store.puts)
		}
	})

	t.Run("expired_token_login_once_two_secrets", func(t *testing.T) {
		cfgDir := t.TempDir()
		writeSAGYAML(t, cfgDir, expiredSAGYAML)
		homeDir := setupExpiredHome(t, time.Now().Add(-time.Hour))

		var loginCount int32
		store := &refreshStorage{}
		opts := RefreshExpiredOptions{
			CfgDir:  cfgDir,
			HomeDir: homeDir,
			Backend: store,
			RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
				atomic.AddInt32(&loginCount, 1)
				writeExpiredToken(t, homeDir, time.Now().Add(2*time.Hour))
				return nil
			},
			Out: io.Discard,
			Err: io.Discard,
		}

		if err := RefreshExpired(context.Background(), nil, opts); err != nil {
			t.Fatalf("RefreshExpired: %v", err)
		}
		if atomic.LoadInt32(&loginCount) != 1 {
			t.Errorf("login called %d times; want 1", loginCount)
		}

		secNames := map[string]bool{}
		for _, n := range store.puts {
			secNames[n] = true
		}
		if !secNames["sag-dep-dep-a.sso"] {
			t.Error("missing secret for dep-a")
		}
		if !secNames["sag-dep-dep-b.sso"] {
			t.Error("missing secret for dep-b")
		}
	})
}

func TestRefreshExpiredNoTerminalLoginFails(t *testing.T) {
	t.Run("login_fails_no_tty", func(t *testing.T) {
		cfgDir := t.TempDir()
		writeSAGYAML(t, cfgDir, expiredSAGYAML)
		homeDir := setupExpiredHome(t, time.Now().Add(-time.Hour))

		store := &refreshStorage{}
		opts := RefreshExpiredOptions{
			CfgDir:  cfgDir,
			HomeDir: homeDir,
			Backend: store,
			RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
				return fmt.Errorf("exit status 1")
			},
			Out: io.Discard,
			Err: io.Discard,
		}

		err := RefreshExpired(context.Background(), nil, opts)
		if err == nil {
			t.Fatal("expected error; got nil")
		}
		if !strings.HasPrefix(err.Error(), "refuse login aws/myprofile") {
			t.Fatalf("error must start with 'refuse login aws/myprofile'; got: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "run sag credential refresh --expired on a terminal") {
			t.Fatalf("error must contain terminal hint; got: %q", err.Error())
		}
		if len(store.puts) != 0 {
			t.Errorf("Backend.Put called despite login failure: %v", store.puts)
		}
	})

	t.Run("login_ok_no_tty", func(t *testing.T) {
		cfgDir := t.TempDir()
		writeSAGYAML(t, cfgDir, expiredSAGYAML)
		homeDir := setupExpiredHome(t, time.Now().Add(-time.Hour))

		store := &refreshStorage{}
		opts := RefreshExpiredOptions{
			CfgDir:  cfgDir,
			HomeDir: homeDir,
			Backend: store,
			RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
				writeExpiredToken(t, homeDir, time.Now().Add(2*time.Hour))
				return nil
			},
			Out: io.Discard,
			Err: io.Discard,
		}

		if err := RefreshExpired(context.Background(), nil, opts); err != nil {
			t.Fatalf("expected nil error; got: %v", err)
		}
	})
}

func TestRefreshExpiredQuietNoStdout(t *testing.T) {
	cases := []struct {
		name        string
		tokenExpiry time.Time
		loginErr    error
	}{
		{
			name:        "no_refresh_needed",
			tokenExpiry: time.Now().Add(2 * time.Hour),
			loginErr:    nil,
		},
		{
			name:        "refresh_ok",
			tokenExpiry: time.Now().Add(-time.Hour),
			loginErr:    nil,
		},
		{
			name:        "refresh_fail",
			tokenExpiry: time.Now().Add(-time.Hour),
			loginErr:    fmt.Errorf("exit status 1"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgDir := t.TempDir()
			writeSAGYAML(t, cfgDir, expiredSAGYAML)
			homeDir := setupExpiredHome(t, tc.tokenExpiry)

			var outBuf bytes.Buffer
			store := &refreshStorage{}
			loginErr := tc.loginErr
			opts := RefreshExpiredOptions{
				CfgDir:  cfgDir,
				HomeDir: homeDir,
				Backend: store,
				Quiet:   true,
				RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
					if loginErr == nil {
						writeExpiredToken(t, homeDir, time.Now().Add(2*time.Hour))
					}
					return loginErr
				},
				Out: &outBuf,
				Err: io.Discard,
			}

			_ = RefreshExpired(context.Background(), nil, opts)
			if outBuf.Len() != 0 {
				t.Errorf("stdout must be empty in --quiet mode; got: %q", outBuf.String())
			}
		})
	}
}

func TestRefreshExpiredConcurrentLock(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, expiredSAGYAML)
	homeDir := setupExpiredHome(t, time.Now().Add(-time.Hour))

	var loginCount int32
	var loginMu sync.Mutex
	loginMu.Lock()

	store := &refreshStorage{}
	makeOpts := func() RefreshExpiredOptions {
		return RefreshExpiredOptions{
			CfgDir:  cfgDir,
			HomeDir: homeDir,
			Backend: store,
			RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
				atomic.AddInt32(&loginCount, 1)
				writeExpiredToken(t, homeDir, time.Now().Add(2*time.Hour))
				return nil
			},
			Out: io.Discard,
			Err: io.Discard,
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := RefreshExpired(context.Background(), nil, makeOpts()); err != nil {
			t.Errorf("goroutine 1: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := RefreshExpired(context.Background(), nil, makeOpts()); err != nil {
			t.Errorf("goroutine 2: %v", err)
		}
	}()
	wg.Wait()

	if atomic.LoadInt32(&loginCount) != 1 {
		t.Errorf("login called %d times; want exactly 1", loginCount)
	}
}

func TestRefreshExpiredSendsReload(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, expiredSAGYAML)
	homeDir := setupExpiredHome(t, time.Now().Add(-time.Hour))

	var reloads []string
	var reloadMu sync.Mutex
	store := &refreshStorage{}
	opts := RefreshExpiredOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: store,
		RunLogin: func(_ context.Context, _ []string, _ *os.File) error {
			writeExpiredToken(t, homeDir, time.Now().Add(2*time.Hour))
			return nil
		},
		DepReloadFn: func(_ context.Context, name string, sec []byte) error {
			reloadMu.Lock()
			reloads = append(reloads, name)
			reloadMu.Unlock()
			if len(sec) == 0 {
				return fmt.Errorf("reload %s: empty secret", name)
			}
			return nil
		},
		Out: io.Discard,
		Err: io.Discard,
	}

	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}

	reloadSet := map[string]bool{}
	for _, n := range reloads {
		reloadSet[n] = true
	}
	if !reloadSet["dep-a"] {
		t.Error("DepReloadFn not called for dep-a")
	}
	if !reloadSet["dep-b"] {
		t.Error("DepReloadFn not called for dep-b")
	}
}
