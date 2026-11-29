//go:build devxe2e

package devx_test

import (
	"os"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func realUserEnv(home string, extra ...string) []string {
	return append(dxh.UserChildEnv(os.Environ(), userRealBinDir), extra...)
}
