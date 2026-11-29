//go:build devxe2e

package devx_test

import (
	"slices"
	"strings"
)

func hasLine(out, line string) bool {
	return slices.Contains(strings.Split(out, "\n"), line)
}
