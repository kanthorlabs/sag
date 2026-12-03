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

func treeDispatchRefresh(args []string, std IO) int {
	for _, tc := range treeCmds {
		if len(tc.path) == 2 && tc.path[0] == "dependency" && tc.path[1] == "refresh" {
			return dispatchTree(tc, args, std)
		}
	}
	panic("dependency refresh not found in tree")
}

func TestCredentialRefreshQuietNeverExitsUsage(t *testing.T) {
	cases := [][]string{
		{"--expired", "--quiet", "--unknown-flag"},
		{"--quiet"},
	}
	for _, args := range cases {
		if code := treeDispatchRefresh(args, refreshTestIO()); code != ExitFailure {
			t.Errorf("treeDispatchRefresh(%v) = %d; want %d", args, code, ExitFailure)
		}
	}
}

func TestCredentialRefreshUsageErrorWithoutQuiet(t *testing.T) {
	if code := treeDispatchRefresh([]string{"--expired", "--unknown-flag"}, refreshTestIO()); code != ExitUsage {
		t.Fatalf("treeDispatchRefresh without --quiet = %d; want %d", code, ExitUsage)
	}
}
