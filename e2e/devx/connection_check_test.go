//go:build devxe2e

package devx_test

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	credentialTests["DXAC12_ConnectionCheck"] = DXAC12_ConnectionCheck
}

func DXAC12_ConnectionCheck(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	if err := dxh.WaitLaunchAgentIdle(ctx, dxh.NewRunner(), uid); err != nil {
		t.Fatalf("DXAC12: wait launch agent idle: %v", err)
	}

	closedPort := freePort(t)
	dsn12 := (&url.URL{
		Scheme: "postgres",
		User:   url.UserPassword("testuser", "testpass"),
		Host:   net.JoinHostPort("host.containers.internal", portString(closedPort)),
		Path:   "/testdb",
	}).String()

	t.Run("exit_1_no_secret", func(t *testing.T) {
		name := "dxac12a"
		code, combined := runSAG(t, ctx, []byte(dsn12),
			"credential", "create", name,
			"--kind", "postgres",
			"--agent", "claude-code",
			"--tls", "disable",
			"--stdin",
		)
		if code != 1 {
			t.Fatalf("DXAC12: create with closed port: exit %d; want 1; output: %s", code, combined)
		}
		if secretExists(ctx, t, dxh.SuiteNames().ResConnSecret(name)) {
			t.Fatalf("DXAC12: secret %s exists after failed create", dxh.SuiteNames().ResConnSecret(name))
		}
	})

	t.Run("accept_failed_check", func(t *testing.T) {
		name := "dxac12b"
		code, combined := runSAG(t, ctx, []byte(dsn12),
			"credential", "create", name,
			"--kind", "postgres",
			"--agent", "claude-code",
			"--tls", "disable",
			"--accept-failed-check",
			"--stdin",
		)
		if code != 0 {
			t.Fatalf("DXAC12: create --accept-failed-check: exit %d; want 0; output: %s", code, combined)
		}
		warnCount := countWarnLines(combined)
		if warnCount != 1 {
			t.Fatalf("DXAC12: --accept-failed-check output has %d warn lines; want 1; output: %s", warnCount, combined)
		}
		if !secretExists(ctx, t, dxh.SuiteNames().ResConnSecret(name)) {
			t.Fatalf("DXAC12: secret %s absent after --accept-failed-check", dxh.SuiteNames().ResConnSecret(name))
		}
	})
}
