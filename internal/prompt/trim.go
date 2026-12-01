package prompt

import (
	"bytes"
	"strings"
)

func TrimSecretBytes(b []byte) []byte {
	return bytes.TrimSpace(b)
}

func TrimAnswerLine(s string) string {
	return strings.TrimSpace(s)
}
