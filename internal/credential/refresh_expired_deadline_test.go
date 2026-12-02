package credential

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/hoststate"
	"github.com/kanthorlabs/sag/internal/instance"
)

const deadlineSAGYAML = `version: 1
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

const deadlineAWSConfig = `[profile myprofile]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = ReadOnly
`

const deadlineStartURL = "https://example.awsapps.com/start"

func deadlineCacheFileName(startURL string) string {
	sum := sha1.Sum([]byte(startURL))
	return hex.EncodeToString(sum[:]) + ".json"
}

func makeDeadlineTestDirs(t *testing.T) (cfgDir, homeDir string) {
	t.Helper()
	cfgDir = t.TempDir()
	homeDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(deadlineSAGYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	awsDir := filepath.Join(homeDir, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(deadlineAWSConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return
}

func writeValidSSOCache(t *testing.T, homeDir string, expiry time.Time) {
	t.Helper()
	cacheDir := filepath.Join(homeDir, ".aws", "sso", "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cacheData := fmt.Sprintf(`{"accessToken":"fake-token","startUrl":"%s","expiresAt":"%s"}`,
		deadlineStartURL, expiry.UTC().Format(time.RFC3339))
	fname := deadlineCacheFileName(deadlineStartURL)
	if err := os.WriteFile(filepath.Join(cacheDir, fname), []byte(cacheData), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoginDeadlineKillsSleepingLogin(t *testing.T) {
	cfgDir, homeDir := makeDeadlineTestDirs(t)

	blocker := make(chan struct{})
	t.Cleanup(func() { close(blocker) })

	opts := RefreshExpiredOptions{
		CfgDir:        cfgDir,
		HomeDir:       homeDir,
		Backend:       newFakeStorage(),
		Quiet:         true,
		LoginDeadline: 100 * time.Millisecond,
		Instance:      instance.Default(),
		Out:           io.Discard,
		Err:           io.Discard,
		RunLogin: func(ctx context.Context, argv []string, tty *os.File) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-blocker:
				return nil
			}
		},
	}
	err := RefreshExpired(context.Background(), nil, opts)
	if err == nil {
		t.Fatal("expected error from deadline, got nil")
	}
	if !strings.HasPrefix(err.Error(), "refuse") {
		t.Errorf("error = %q; want refuse prefix", err.Error())
	}
}

func TestSignalCancelStopsLogin(t *testing.T) {
	cfgDir, homeDir := makeDeadlineTestDirs(t)

	blocker := make(chan struct{})
	t.Cleanup(func() { close(blocker) })

	parentCtx, cancel := context.WithCancel(context.Background())

	opts := RefreshExpiredOptions{
		CfgDir:        cfgDir,
		HomeDir:       homeDir,
		Backend:       newFakeStorage(),
		Quiet:         true,
		LoginDeadline: 10 * time.Second,
		Instance:      instance.Default(),
		Out:           io.Discard,
		Err:           io.Discard,
		RunLogin: func(ctx context.Context, argv []string, tty *os.File) error {
			cancel()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-blocker:
				return nil
			}
		},
	}
	err := RefreshExpired(parentCtx, nil, opts)
	if err == nil {
		t.Fatal("expected error from cancellation, got nil")
	}
	if !strings.HasPrefix(err.Error(), "refuse") {
		t.Errorf("error = %q; want refuse prefix", err.Error())
	}
}

func TestBoundedLockWaitWithQuiet(t *testing.T) {
	cfgDir, homeDir := makeDeadlineTestDirs(t)

	lockPath := filepath.Join(cfgDir, "lock")
	held, err := hoststate.AcquireLockWaitContext(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("hold lock: %v", err)
	}
	t.Cleanup(func() { held.Release() })

	fakeLock := func(ctx context.Context, path string) (*hoststate.Lock, error) {
		return hoststate.AcquireLockWaitContext(ctx, path)
	}

	opts := RefreshExpiredOptions{
		CfgDir:        cfgDir,
		HomeDir:       homeDir,
		Backend:       newFakeStorage(),
		Quiet:         true,
		LoginDeadline: 80 * time.Millisecond,
		AcquireLockFn: fakeLock,
		Instance:      instance.Default(),
		Out:           io.Discard,
		Err:           io.Discard,
	}
	err = RefreshExpired(context.Background(), nil, opts)
	if err == nil {
		t.Fatal("expected lock timeout error, got nil")
	}
	if !strings.HasPrefix(err.Error(), "refuse lock") {
		t.Errorf("error = %q; want 'refuse lock' prefix", err.Error())
	}
}

func TestUnboundedLockWaitWithoutQuiet(t *testing.T) {
	cfgDir, homeDir := makeDeadlineTestDirs(t)
	writeValidSSOCache(t, homeDir, time.Now().Add(2*time.Hour))
	lockPath := filepath.Join(cfgDir, "lock")

	lock, err := hoststate.AcquireLockWaitContext(context.Background(), lockPath)
	if err != nil {
		t.Fatalf("hold lock: %v", err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(60 * time.Millisecond)
		lock.Release()
		close(released)
	}()

	opts := RefreshExpiredOptions{
		CfgDir:   cfgDir,
		HomeDir:  homeDir,
		Backend:  newFakeStorage(),
		Quiet:    false,
		Instance: instance.Default(),
		Out:      io.Discard,
		Err:      io.Discard,
	}
	tty, _ := os.Open(os.DevNull)
	defer tty.Close()

	err = RefreshExpired(context.Background(), tty, opts)
	<-released
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
