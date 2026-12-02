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
		path:         []string{"credential", "list"},
		kind:         kindHostOnly,
		synopsisArgs: "[--json]",
		newFlags:     credentialListNewFlags,
		run:          credentialListRun,
	},
	{
		path:         []string{"credential", "inspect"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> [--json]",
		newFlags:     credentialInspectNewFlags,
		run:          credentialInspectRun,
	},
	{
		path:         []string{"credential", "delete"},
		kind:         kindHostOnly,
		synopsisArgs: "<name>",
		newFlags:     func() *flag.FlagSet { return flag.NewFlagSet("sag credential delete", flag.ContinueOnError) },
		run:          credentialDeleteRun,
	},
	{
		path:         []string{"credential", "create"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> --kind <kind> [--backend podman|aws-sm | --group <name> [--existing-key <key>]] [--agent <sub>]... [--description <text>] [--tls disable|verify-full|insecure-skip-verify] [--tls-ca <path>] [--via <dep>] [--stdin] [--accept-failed-check]\n       sag credential create <name> --kind aws-ssm --target <id> --region <region> --profile <profile> [--document <doc>] [--accept-failed-check]",
		newFlags:     credentialCreateNewFlags,
		run:          credentialCreateRun,
	},
	{
		path:         []string{"credential", "login"},
		kind:         kindHostOnly,
		synopsisArgs: "aws/<profile> -- <argv>...",
		newFlags:     credentialLoginNewFlags,
		run:          credentialLoginRun,
	},
	{
		path:         []string{"credential", "refresh"},
		kind:         kindHostOnly,
		synopsisArgs: "<dep>\n       sag credential refresh --expired [--quiet] [--detach]",
		newFlags:     credentialRefreshNewFlags,
		run:          credentialRefreshRun,
	},
	{
		path:         []string{"credential", "update"},
		kind:         kindHostOnly,
		synopsisArgs: "<name> [--via <dep> | --no-via] [--agent <sub>]... [--description <text>] [--rename <new>]",
		newFlags:     credentialUpdateNewFlags,
		run:          credentialUpdateRun,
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
