//go:build devxe2e

package devx_test

import (
	"context"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	awsTests["SGAC21_AWSGroupCredential"] = func(t *testing.T, ctx context.Context) {
		SGAC21_AWSGroupCredential(t, ctx)
	}
}

func SGAC21_AWSGroupCredential(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureLocalStack(t)
	t.Skip("SG-AC21 e2e not yet implemented")
}
