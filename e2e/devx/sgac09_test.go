//go:build devxe2e

package devx_test

import (
	"context"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	groupTests["SGAC09_GroupedResources"] = func(t *testing.T, ctx context.Context) {
		SGAC09_GroupedResources(t, ctx)
	}
}

func SGAC09_GroupedResources(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	r := dxh.NewRunner()
	for _, name := range []string{"sgac08-orders", "sgac08-users"} {
		out, err := r.Output(ctx, "podman", "exec", "sag", "sag", "resource", "test", name)
		if err != nil {
			t.Fatalf("SGAC09: sag resource test %s: %v\n%s", name, err, out)
		}
	}
}
