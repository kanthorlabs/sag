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
		{"--expired", "--quiet", "--unknown-flag"},
		{"--quiet"},
	}
	for _, args := range cases {
		if code := credentialRefresh(args, refreshTestIO()); code != ExitFailure {
			t.Errorf("credentialRefresh(%v) = %d; want %d", args, code, ExitFailure)
		}
	}
}

func TestCredentialRefreshUsageErrorWithoutQuiet(t *testing.T) {
	if code := credentialRefresh([]string{"--expired", "--unknown-flag"}, refreshTestIO()); code != ExitUsage {
		t.Fatalf("credentialRefresh without --quiet = %d; want %d", code, ExitUsage)
	}
}
