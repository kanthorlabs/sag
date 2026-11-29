//go:build devxe2e

package devx_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func canaryHostDSN(t *testing.T, ctx context.Context) string {
	t.Helper()
	parts := dxh.ActiveCanaryParts
	pgPortOut, err := dxh.NewRunner().Output(ctx, "podman", "port", "sag-canary-pg", "5432/tcp")
	if err != nil {
		t.Fatalf("get canary PG host port: %v", err)
	}
	pgHostPort := strings.TrimSpace(string(pgPortOut))
	if i := strings.LastIndex(pgHostPort, ":"); i >= 0 {
		pgHostPort = pgHostPort[i+1:]
	}
	canaryURL := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(parts.User, parts.Password),
		Host:   "host.containers.internal:" + pgHostPort,
		Path:   "/" + parts.Database,
	}
	return canaryURL.String()
}
