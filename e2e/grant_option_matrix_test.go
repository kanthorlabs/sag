//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/harness"
	"github.com/kanthorlabs/sag/internal/adapter/postgres"
	"github.com/kanthorlabs/sag/internal/approval"
	"github.com/kanthorlabs/sag/internal/core"
)

func init() {
	harness.Register(harness.AC{
		ID:    "AC41",
		Phase: harness.PhaseParallel,
		Run:   AC41_GrantOptionMatrix,
	})
}

func AC41_GrantOptionMatrix(t *testing.T, _ harness.Env) {
	withGrant := postgres.NewDialect(core.ResourceConfig{Grants: []string{"explain-analyze"}}, approval.Target{})

	for _, text := range []string{
		"EXPLAIN (ANALYZE, BUFFERS, TIMING, SUMMARY) SELECT 1",
		"EXPLAIN ANALYZE SELECT 1",
	} {
		t.Run("allowed: "+text, func(t *testing.T) {
			tree, err := withGrant.Parse(text)
			if err != nil {
				t.Fatalf("Parse(%q) = %v; want nil", text, err)
			}
			if err := withGrant.ValidateStatic(tree); err != nil {
				t.Fatalf("ValidateStatic(%q) = %v; want nil", text, err)
			}
			if _, err := withGrant.Render(tree); err != nil {
				t.Fatalf("Render(%q) = %v; want nil", text, err)
			}
		})
	}

	for _, tc := range []struct{ text, reason string }{
		{"EXPLAIN (ANALYZE, SETTINGS) SELECT 1", "statement rejected: explain_option"},
		{"EXPLAIN (WAL) SELECT 1", "statement rejected: explain_option"},
		{"EXPLAIN (SERIALIZE) SELECT 1", "statement rejected: explain_option"},
		{"EXPLAIN (MEMORY) SELECT 1", "statement rejected: explain_option"},
		{"EXPLAIN (GENERIC_PLAN) SELECT 1", "statement rejected: explain_option"},
	} {
		t.Run("rejected: "+tc.text, func(t *testing.T) {
			tree, err := withGrant.Parse(tc.text)
			if err != nil {
				t.Fatalf("Parse(%q) = %v; want nil", tc.text, err)
			}
			err = withGrant.ValidateStatic(tree)
			if err == nil {
				t.Fatalf("ValidateStatic(%q) = nil; want %q", tc.text, tc.reason)
			}
			if err.Error() != "query_rejected: "+tc.reason {
				t.Fatalf("ValidateStatic(%q) = %v; want error containing %q", tc.text, err, tc.reason)
			}
		})
	}
}
