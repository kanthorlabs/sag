package cli

import "strings"

func containerErrorText(stderr string) string {
	return strings.TrimPrefix(strings.TrimSpace(stderr), "sag: ")
}
