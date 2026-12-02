package cli

import (
	"bytes"
	"strings"
	"testing"
)

func refreshTestIO() IO {
	return IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
}

func TestCredentialRefreshQuietNeverExitsUsage(t *testing.T) {
	cases := [][]string{
		{"--quiet"},
	}
	for _, args := range cases {
		if code := callCredentialRefresh(args, refreshTestIO()); code != ExitFailure {
			t.Errorf("callCredentialRefresh(%v) = %d; want %d", args, code, ExitFailure)
		}
	}
}
