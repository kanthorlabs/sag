package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
)

type treeCmd struct {
	path         []string
	kind         commandKind
	synopsisArgs string
	newFlags     func() *flag.FlagSet
	run          func(fs *flag.FlagSet, positionals []string, std IO) int
	hidden       bool
}

var treeCmds = []treeCmd{
	{
		path:     []string{"version"},
		kind:     kindAny,
		newFlags: func() *flag.FlagSet { return flag.NewFlagSet("sag version", flag.ContinueOnError) },
		run:      versionRun,
	},
	{
		path:     []string{"serve"},
		kind:     kindInternal,
		newFlags: func() *flag.FlagSet { return flag.NewFlagSet("sag serve", flag.ContinueOnError) },
		run:      serveTreeRun,
	},
	{
		path:         []string{"config", "check"},
		kind:         kindAny,
		synopsisArgs: "[--config <path>]",
		newFlags:     configCheckNewFlags,
		run:          configCheckRun,
	},
}

func matchesTree(args []string, tc treeCmd) bool {
	return len(args) >= len(tc.path) && slices.Equal(args[:len(tc.path)], tc.path)
}

func dispatchTree(tc treeCmd, args []string, std IO) int {
	fs := tc.newFlags()
	fs.SetOutput(io.Discard)
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			renderHelp(tc, std.Out)
			return ExitOK
		}
		fmt.Fprintln(std.Err, synopsisLine(tc))
		return ExitUsage
	}
	return tc.run(fs, positionals, std)
}
