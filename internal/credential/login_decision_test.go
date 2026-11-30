package credential

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/depstatus"
)

func writeRefreshableCacheToken(t *testing.T, homeDir string, accessExpiry time.Time) {
	t.Helper()
	raw, err := json.Marshal(map[string]string{
		"accessToken":           "fake-access",
		"expiresAt":             accessExpiry.UTC().Format(time.RFC3339),
		"refreshToken":          "fake-refresh",
		"clientId":              "fake-client",
		"clientSecret":          "fake-client-key",
		"registrationExpiresAt": time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339),
		"region":                "us-east-1",
		"startUrl":              startUrl,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(homeDir, ".aws", "sso", "cache", cacheFileName(startUrl))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

type reloadScript struct {
	answers []error
	calls   int
}

func (r *reloadScript) reload(_ context.Context, _ string, _ []byte) error {
	r.calls++
	if r.calls <= len(r.answers) {
		return r.answers[r.calls-1]
	}
	return nil
}

func TestRefreshExpiredWithoutDaemonSkipsLoginForFreshToken(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, expiredSAGYAML)
	homeDir := setupExpiredHome(t, time.Now().Add(59*time.Minute))

	logins := 0
	opts := RefreshExpiredOptions{
		CfgDir:   cfgDir,
		HomeDir:  homeDir,
		Backend:  &refreshStorage{},
		RunLogin: func(context.Context, []string, *os.File) error { logins++; return nil },
		Out:      io.Discard,
		Err:      io.Discard,
	}
	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if logins != 0 {
		t.Fatalf("login ran %d times for a token valid for 59 minutes; want 0", logins)
	}
}

func TestRefreshExpiredWithoutDaemonSkipsLoginForRefreshableToken(t *testing.T) {
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, expiredSAGYAML)
	homeDir := setupExpiredHome(t, time.Now().Add(-time.Hour))
	writeRefreshableCacheToken(t, homeDir, time.Now().Add(-time.Hour))

	logins := 0
	opts := RefreshExpiredOptions{
		CfgDir:   cfgDir,
		HomeDir:  homeDir,
		Backend:  &refreshStorage{},
		RunLogin: func(context.Context, []string, *os.File) error { logins++; return nil },
		Out:      io.Discard,
		Err:      io.Discard,
	}
	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if logins != 0 {
		t.Fatalf("login ran %d times for a refreshable token; want 0", logins)
	}
}

func daemonRefreshOptions(t *testing.T, reload *reloadScript, logins *int) RefreshExpiredOptions {
	t.Helper()
	cfgDir, homeDir := setupDepStatusHome(t, time.Now().Add(-time.Hour))
	writeRefreshableCacheToken(t, homeDir, time.Now().Add(-time.Hour))
	return RefreshExpiredOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: newFakeDepStorage(),
		Quiet:   true,
		RunLogin: func(context.Context, []string, *os.File) error {
			*logins++
			writeRefreshableCacheToken(t, homeDir, time.Now().Add(time.Hour))
			return nil
		},
		DepReloadFn:    reload.reload,
		DaemonStatusFn: loginRequiredDaemonStatus("dep-a"),
		Out:            io.Discard,
		Err:            io.Discard,
	}
}

func TestRefreshExpiredDaemonPushesRefreshableCacheToken(t *testing.T) {
	reload := &reloadScript{}
	logins := 0
	opts := daemonRefreshOptions(t, reload, &logins)
	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if logins != 0 || reload.calls != 1 {
		t.Fatalf("logins = %d, reloads = %d; want 0 logins and 1 reload", logins, reload.calls)
	}
}

func TestRefreshExpiredDaemonLogsInWhenReloadAnswersLoginRequired(t *testing.T) {
	reload := &reloadScript{answers: []error{depstatus.ErrLoginRequired}}
	logins := 0
	opts := daemonRefreshOptions(t, reload, &logins)
	if err := RefreshExpired(context.Background(), nil, opts); err != nil {
		t.Fatalf("RefreshExpired: %v", err)
	}
	if logins != 1 || reload.calls != 2 {
		t.Fatalf("logins = %d, reloads = %d; want 1 login and 2 reloads", logins, reload.calls)
	}
}

func TestRefreshExpiredDaemonReportsLoginRequiredAfterLogin(t *testing.T) {
	reload := &reloadScript{answers: []error{depstatus.ErrLoginRequired, depstatus.ErrLoginRequired}}
	logins := 0
	opts := daemonRefreshOptions(t, reload, &logins)
	err := RefreshExpired(context.Background(), nil, opts)
	if !errors.Is(err, depstatus.ErrLoginRequired) {
		t.Fatalf("RefreshExpired error = %v; want login_required", err)
	}
	if logins != 1 {
		t.Fatalf("logins = %d; want 1", logins)
	}
}

func dependencyRefreshOptions(t *testing.T, reload *reloadScript, logins *int) (RefreshDepOptions, string) {
	t.Helper()
	cfgDir := t.TempDir()
	writeSAGYAML(t, cfgDir, refreshSAGYAML)
	homeDir := setupRefreshHome(t, time.Now().Add(-time.Hour))
	writeRefreshableCacheToken(t, homeDir, time.Now().Add(-time.Hour))
	return RefreshDepOptions{
		CfgDir:  cfgDir,
		HomeDir: homeDir,
		Backend: &refreshStorage{},
		RunSSOLogin: func(context.Context, string, *os.File) error {
			*logins++
			writeRefreshableCacheToken(t, homeDir, time.Now().Add(time.Hour))
			return nil
		},
		DepReloadFn: reload.reload,
		Out:         io.Discard,
		Err:         io.Discard,
	}, "bastion"
}

func TestRefreshDependencySkipsLoginForRefreshableToken(t *testing.T) {
	reload := &reloadScript{}
	logins := 0
	opts, name := dependencyRefreshOptions(t, reload, &logins)
	if err := RefreshDependency(context.Background(), name, nil, opts); err != nil {
		t.Fatalf("RefreshDependency: %v", err)
	}
	if logins != 0 || reload.calls != 1 {
		t.Fatalf("logins = %d, reloads = %d; want 0 logins and 1 reload", logins, reload.calls)
	}
}

func TestRefreshDependencyLogsInWhenReloadAnswersLoginRequired(t *testing.T) {
	reload := &reloadScript{answers: []error{depstatus.ErrLoginRequired}}
	logins := 0
	opts, name := dependencyRefreshOptions(t, reload, &logins)
	if err := RefreshDependency(context.Background(), name, nil, opts); err != nil {
		t.Fatalf("RefreshDependency: %v", err)
	}
	if logins != 1 || reload.calls != 2 {
		t.Fatalf("logins = %d, reloads = %d; want 1 login and 2 reloads", logins, reload.calls)
	}
}

func TestRefreshDependencyStopsAfterOneLogin(t *testing.T) {
	reload := &reloadScript{answers: []error{depstatus.ErrLoginRequired, depstatus.ErrLoginRequired}}
	logins := 0
	opts, name := dependencyRefreshOptions(t, reload, &logins)
	err := RefreshDependency(context.Background(), name, nil, opts)
	if !errors.Is(err, depstatus.ErrLoginRequired) {
		t.Fatalf("RefreshDependency error = %v; want login_required", err)
	}
	if logins != 1 || reload.calls != 2 {
		t.Fatalf("logins = %d, reloads = %d; want 1 login and 2 reloads", logins, reload.calls)
	}
}

func TestRefreshDependencyLogsInOnceForDeadCacheToken(t *testing.T) {
	reload := &reloadScript{answers: []error{depstatus.ErrLoginRequired, depstatus.ErrLoginRequired}}
	logins := 0
	opts, name := dependencyRefreshOptions(t, reload, &logins)
	setupDeadCacheToken(t, opts.HomeDir)
	err := RefreshDependency(context.Background(), name, nil, opts)
	if !errors.Is(err, depstatus.ErrLoginRequired) {
		t.Fatalf("RefreshDependency error = %v; want login_required", err)
	}
	if logins != 1 || reload.calls != 1 {
		t.Fatalf("logins = %d, reloads = %d; want 1 login and 1 reload", logins, reload.calls)
	}
}

func setupDeadCacheToken(t *testing.T, homeDir string) {
	t.Helper()
	path := filepath.Join(homeDir, ".aws", "sso", "cache", cacheFileName(startUrl))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
