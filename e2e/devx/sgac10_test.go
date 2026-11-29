//go:build devxe2e

package devx_test

import (
	"context"
	"testing"
)

func SGAC10_DeleteGroupedCredential(t *testing.T, ctx context.Context) {
	t.Helper()
	t.Skip("SG-AC10 e2e not yet wired into suite")
}
