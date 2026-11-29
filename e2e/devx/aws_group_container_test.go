//go:build devxe2e

package devx_test

import (
	"context"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	awsTests["SGAC24_AWSGroupContainerE2E"] = func(t *testing.T, ctx context.Context) {
		SGAC24_AWSGroupContainerE2E(t, ctx)
	}
}

func SGAC24_AWSGroupContainerE2E(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureLocalStack(t)
	t.Skip("SG-AC24 e2e not yet implemented")
}
