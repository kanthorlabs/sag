package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/hoststate"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
)

func TestCredentialRefreshExpiredDoesNotDeadlockOnHostLock(t *testing.T) {
	cfgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte("version: 1\nserver:\n  tls_cert: secret:sag-tls-cert\n  tls_key: secret:sag-tls-key\nresources: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := service.Config{Podman: podman.Runner{Path: "/dev/null"}, CfgDir: cfgDir}
	oldLock, oldNoLock := buildCfgFn, buildCfgNoLockFn
	t.Cleanup(func() { buildCfgFn, buildCfgNoLockFn = oldLock, oldNoLock })
	buildCfgFn = func() (service.Config, func(), error) {
		lock, err := hoststate.AcquireLock(hoststate.Paths{Lock: filepath.Join(cfgDir, "lock")})
		if err != nil {
			return service.Config{}, func() {}, err
		}
		return cfg, func() { _ = lock.Release() }, nil
	}
	buildCfgNoLockFn = func() (service.Config, func(), error) {
		return cfg, func() {}, nil
	}
	t.Setenv("HOME", t.TempDir())

	done := make(chan int, 1)
	std := refreshTestIO()
	go func() { done <- callCredentialRefresh([]string{"--expired", "--quiet"}, std) }()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Fatalf("callCredentialRefresh --expired = %d; want %d; stderr: %s", code, ExitOK, std.Err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("credentialRefresh --expired did not return within 10 s; it waits on the host lock that it holds")
	}
}
