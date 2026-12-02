package cli

import (
	"bytes"
	"context"
	"flag"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/daemon"
)

func TestTreeHelpExitsZeroToStdout(t *testing.T) {
	saved := runDaemon
	t.Cleanup(func() { runDaemon = saved })
	runDaemon = func(_ context.Context, _ daemon.Options) error { return nil }

	for _, tc := range treeCmds {
		if tc.hidden {
			continue
		}
		name := strings.Join(tc.path, " ")
		t.Run(name+"/help_long", func(t *testing.T) {
			out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
			std := IO{
				In:         strings.NewReader(""),
				Out:        out,
				Err:        errOut,
				IsTerminal: func(any) bool { return false },
				Mode:       ModeContainer,
			}
			args := append(append([]string{}, tc.path...), "--help")
			if code := Run(args, std); code != ExitOK {
				t.Fatalf("Run(%v) = %d; want 0 (stderr: %q)", args, code, errOut.String())
			}
			if out.Len() == 0 {
				t.Fatalf("Run(%v): stdout is empty; want help text", args)
			}
			if errOut.Len() != 0 {
				t.Fatalf("Run(%v): stderr = %q; want empty", args, errOut.String())
			}
		})
		t.Run(name+"/help_short", func(t *testing.T) {
			out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
			std := IO{
				In:         strings.NewReader(""),
				Out:        out,
				Err:        errOut,
				IsTerminal: func(any) bool { return false },
				Mode:       ModeContainer,
			}
			args := append(append([]string{}, tc.path...), "-h")
			if code := Run(args, std); code != ExitOK {
				t.Fatalf("Run(%v) = %d; want 0 (stderr: %q)", args, code, errOut.String())
			}
			if out.Len() == 0 {
				t.Fatalf("Run(%v): stdout is empty; want help text", args)
			}
		})
	}
}

func TestTreeHelpContainsAllFlags(t *testing.T) {
	for _, tc := range treeCmds {
		name := strings.Join(tc.path, " ")
		t.Run(name, func(t *testing.T) {
			out := &bytes.Buffer{}
			renderHelp(tc, out)
			help := out.String()
			tc.newFlags().VisitAll(func(f *flag.Flag) {
				if !strings.Contains(help, "--"+f.Name) {
					t.Errorf("flag --%s not found in help output:\n%s", f.Name, help)
				}
			})
		})
	}
}

func TestHiddenCommandAbsentFromTopUsage(t *testing.T) {
	const hiddenPath = "hidden-sentinel"
	saved := treeCmds
	t.Cleanup(func() { treeCmds = saved })
	treeCmds = append(treeCmds, treeCmd{
		path:   []string{hiddenPath},
		kind:   kindAny,
		hidden: true,
		newFlags: func() *flag.FlagSet {
			return flag.NewFlagSet("sag "+hiddenPath, flag.ContinueOnError)
		},
		run: func(_ *flag.FlagSet, _ []string, std IO) int { return ExitOK },
	})

	out := &bytes.Buffer{}
	renderTopUsage(out)
	if strings.Contains(out.String(), hiddenPath) {
		t.Fatalf("renderTopUsage contains hidden command %q:\n%s", hiddenPath, out.String())
	}
}

func TestVisibleCommandAppearsInTopUsage(t *testing.T) {
	const visiblePath = "visible-sentinel"
	saved := treeCmds
	t.Cleanup(func() { treeCmds = saved })
	treeCmds = append(treeCmds, treeCmd{
		path:   []string{visiblePath},
		kind:   kindAny,
		hidden: false,
		newFlags: func() *flag.FlagSet {
			return flag.NewFlagSet("sag "+visiblePath, flag.ContinueOnError)
		},
		run: func(_ *flag.FlagSet, _ []string, std IO) int { return ExitOK },
	})

	out := &bytes.Buffer{}
	renderTopUsage(out)
	if !strings.Contains(out.String(), visiblePath) {
		t.Fatalf("renderTopUsage missing visible command %q:\n%s", visiblePath, out.String())
	}
}

func TestRawHasFlagMatchesParserForms(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--quiet"}, true},
		{[]string{"-quiet"}, true},
		{[]string{"--quiet=true"}, true},
		{[]string{"-quiet=false"}, true},
		{[]string{"--quieter"}, false},
		{[]string{"x", "--", "--quiet"}, false},
		{[]string{}, false},
	}
	for _, c := range cases {
		if got := rawHasFlag(c.args, "quiet"); got != c.want {
			t.Errorf("rawHasFlag(%q) = %v; want %v", c.args, got, c.want)
		}
	}
}
