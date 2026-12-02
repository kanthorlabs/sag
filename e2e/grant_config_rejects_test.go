//go:build e2e

package e2e

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/harness"
	"github.com/kanthorlabs/sag/internal/config"
)

func init() {
	harness.Register(harness.AC{
		ID:    "AC40",
		Phase: harness.PhaseParallel,
		Run:   AC40_GrantConfigRejects,
	})
}

func configTestdataDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "internal", "config", "testdata")
}

func AC40_GrantConfigRejects(t *testing.T, _ harness.Env) {
	dir := configTestdataDir()

	for _, tc := range []struct {
		fixture string
		want    string
	}{
		{"grants-unknown.yaml", "unknown grant no-such-grant"},
		{"grants-duplicate.yaml", "duplicates grants[0]"},
		{"grants-wrong-kind.yaml", "does not apply to kind mysql"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			_, err := config.Load(filepath.Join(dir, tc.fixture))
			if err == nil {
				t.Fatalf("Load(%s) accepted; want error containing %q", tc.fixture, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load(%s) error = %q; want it to contain %q", tc.fixture, err.Error(), tc.want)
			}
		})
	}

	t.Run("absent grants loads as empty", func(t *testing.T) {
		cfg, err := config.Load(filepath.Join(dir, "valid.yaml"))
		if err != nil {
			t.Fatalf("Load(valid.yaml) = %v; want nil", err)
		}
		for name, res := range cfg.Resources {
			if res.Grants == nil {
				t.Fatalf("resource %s: Grants is nil; want []string{}", name)
			}
		}
	})
}
