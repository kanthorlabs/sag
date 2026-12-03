package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
)

type treeCmd struct {
	path          []string
	kind          commandKind
	synopsisArgs  string
	newFlags      func() *flag.FlagSet
	run           func(fs *flag.FlagSet, positionals []string, std IO) int
	dispatch      func(tc treeCmd, args []string, std IO) int
	quietFallback bool
	hidden        bool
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
	{
		path:         []string{"logs", "daemon"},
		kind:         kindHostOnly,
		synopsisArgs: "[--follow] [--since <duration>] [--tail <n>]",
		newFlags:     logsDaemonNewFlags,
		run:          logsDaemonRun,
	},
	{
		path:         []string{"logs", "audit"},
		kind:         kindHostOnly,
		synopsisArgs: "[--date <YYYY-MM-DD>] [--from <YYYY-MM-DD>] [--to <YYYY-MM-DD>]",
		newFlags:     logsAuditNewFlags,
		run:          logsAuditRun,
	},
	{
		path:     []string{"service", "start"},
		kind:     kindHostOnly,
		newFlags: func() *flag.FlagSet { return flag.NewFlagSet("sag service start", flag.ContinueOnError) },
		run:      serviceStartRun,
	},
	{
		path:     []string{"service", "stop"},
		kind:     kindHostOnly,
		newFlags: func() *flag.FlagSet { return flag.NewFlagSet("sag service stop", flag.ContinueOnError) },
		run:      serviceStopRun,
	},
	{
		path:         []string{"resource", "list"},
		kind:         kindHostOnly,
		synopsisArgs: "[--json]",
		newFlags:     resourceListNewFlags,
		run:          resourceListRun,
	},
	{
		path:         []string{"resource", "inspect"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> [--json]",
		newFlags:     resourceInspectNewFlags,
		run:          resourceInspectRun,
	},
	{
		path:         []string{"resource", "delete"},
		kind:         kindHostOnly,
		synopsisArgs: "<name>",
		newFlags:     func() *flag.FlagSet { return flag.NewFlagSet("sag resource delete", flag.ContinueOnError) },
		run:          resourceDeleteRun,
	},
	{
		path:         []string{"resource", "create"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> --kind <kind> [--backend podman|aws-sm | --group <name> [--existing-key <key>]] [--agent <sub>]... [--description <text>] [--tls disable|verify-full|insecure-skip-verify] [--tls-ca <path>] [--via <dep>] [--stdin] [--accept-failed-check]",
		newFlags:     resourceCreateNewFlags,
		run:          resourceCreateRun,
	},
	{
		path:         []string{"resource", "update"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> [--via <dep> | --no-via] [--agent <sub>]... [--description <text>] [--rename <new>]",
		newFlags:     resourceUpdateNewFlags,
		run:          resourceUpdateRun,
	},
	{
		path:         []string{"dependency", "list"},
		kind:         kindHostOnly,
		synopsisArgs: "[--json]",
		newFlags:     dependencyListNewFlags,
		run:          dependencyListRun,
	},
	{
		path:         []string{"dependency", "inspect"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> [--json]",
		newFlags:     dependencyInspectNewFlags,
		run:          dependencyInspectRun,
	},
	{
		path:         []string{"dependency", "delete"},
		kind:         kindHostOnly,
		synopsisArgs: "<name>",
		newFlags:     func() *flag.FlagSet { return flag.NewFlagSet("sag dependency delete", flag.ContinueOnError) },
		run:          dependencyDeleteRun,
	},
	{
		path:         []string{"dependency", "create"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> --kind aws-ssm --target <id> --region <region> --profile <profile> [--document <doc>] [--accept-failed-check]",
		newFlags:     dependencyCreateNewFlags,
		run:          dependencyCreateRun,
	},
	{
		path:         []string{"dependency", "login"},
		kind:         kindHostOnly,
		synopsisArgs: "aws/<profile> -- <argv>...",
		newFlags:     dependencyLoginNewFlags,
		dispatch:     dependencyLoginDispatch,
	},
	{
		path:          []string{"dependency", "refresh"},
		kind:          kindHostOnly,
		synopsisArgs:  "<dep>\n       sag dependency refresh --expired [--quiet] [--detach]",
		newFlags:      dependencyRefreshNewFlags,
		run:           dependencyRefreshRun,
		quietFallback: true,
	},
}

func matchesTree(args []string, tc treeCmd) bool {
	return len(args) >= len(tc.path) && slices.Equal(args[:len(tc.path)], tc.path)
}

func rawHasFlag(args []string, name string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		for _, form := range []string{"--" + name, "-" + name} {
			if a == form || strings.HasPrefix(a, form+"=") {
				return true
			}
		}
	}
	return false
}

func dispatchTree(tc treeCmd, args []string, std IO) int {
	if tc.dispatch != nil {
		return tc.dispatch(tc, args, std)
	}
	fs := tc.newFlags()
	fs.SetOutput(io.Discard)
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			renderHelp(tc, std.Out)
			return ExitOK
		}
		fmt.Fprintln(std.Err, synopsisLine(tc))
		if tc.quietFallback && rawHasFlag(args, "quiet") {
			return ExitFailure
		}
		return ExitUsage
	}
	return tc.run(fs, positionals, std)
}
