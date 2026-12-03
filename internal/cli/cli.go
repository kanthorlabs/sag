package cli

import (
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/daemon"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/sql"
)

var Version = "dev"

const (
	ExitOK      = 0
	ExitFailure = 1
	ExitUsage   = 2
	ExitRefusal = 3
)

const usage = `usage:
  sag bootstrap [--auto-approve <name>@<version>]... [--autostart yes|no] [--accept-podman-version]
  sag service start
  sag service stop
  sag resource create <name> --kind <kind> [--backend podman|aws-sm | --group <name> [--existing-key <key>]] [--agent <sub>]... [--description <text>] [--tls disable|verify-full|insecure-skip-verify] [--tls-ca <path>] [--via <dep>] [--stdin] [--accept-failed-check]
  sag dependency create <name> --kind aws-ssm --target <id> --region <region> --profile <profile> [--document <doc>] [--accept-failed-check]
  sag dependency refresh <dep>
  sag resource list [--json]
  sag dependency list [--json]
  sag resource inspect <name> [--json]
  sag dependency inspect <name> [--json]
  sag resource delete <name>
  sag dependency delete <name>
  sag resource update <name> [--via <dep> | --no-via] [--agent <sub>]... [--description <text>] [--rename <new>]
  sag dependency login aws/<profile> -- <argv>...
  sag storage login [--static]
  sag logs daemon [--follow] [--since <duration>] [--tail <n>]
  sag logs audit [--date <YYYY-MM-DD>]
  sag agent setup <claude-code|pi>
  sag serve
  sag config check [--config <path>]
  sag resource test <name>|--all
  sag jwt generate <sub> [--name <display>]
  sag extension approve <resource>
  sag extension revoke <resource>
  sag version`

type IO struct {
	In         io.Reader
	Out        io.Writer
	Err        io.Writer
	IsTerminal func(stream any) bool
	Mode       Mode
}

func StdIO() IO {
	return IO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr, IsTerminal: isTerminal}
}

type Paths struct {
	Config    string
	Secrets   string
	SecretUID int
	State     string
}

var paths = Paths{
	Config:    config.DefaultPath,
	Secrets:   secret.Dir,
	SecretUID: secret.ContainerUID,
	State:     "/var/lib/sag",
}

type command struct {
	path []string
	run  func(args []string, std IO) int
	kind commandKind
}

var commands = []command{
	{path: []string{"bootstrap"}, run: bootstrapCmd, kind: kindHostOnly},
	{path: []string{"storage", "login"}, run: storageLogin, kind: kindHostOnly},
	{path: []string{"agent", "setup"}, run: agentSetup, kind: kindHostOnly},
	{path: []string{"resource", "test"}, run: resourceTest, kind: kindHostOnly},
	{path: []string{"jwt", "generate"}, run: jwtGenerate, kind: kindHostOnly},
	{path: []string{"extension", "approve"}, run: extensionApprove, kind: kindHostOnly},
	{path: []string{"extension", "revoke"}, run: extensionRevoke, kind: kindHostOnly},
	{path: []string{"storage", "check"}, run: storageCheck, kind: kindInternal},
	{path: []string{"resource", "check"}, run: resourceCheck, kind: kindInternal},
	{path: []string{"audit", "read"}, run: auditRead, kind: kindInternal},
	{path: []string{"agent", "issue"}, run: agentIssue, kind: kindInternal},
	{path: []string{"dep", "reload"}, run: depReload, kind: kindInternal},
	{path: []string{"dep", "status"}, run: depStatus, kind: kindInternal},
	{path: []string{"secret", "cat"}, run: secretCat, kind: kindInternal},
	{path: []string{"resource", "copy-aws"}, run: resourceCopyAWS, kind: kindInternal},
}

func Run(args []string, std IO) int {
	return RunWith(args, std, nil)
}

func RunWith(args []string, std IO, wrap func(sql.Dialect) sql.Dialect) int {
	if err := daemon.ApplyProcessRules(); err != nil {
		return fail(std, err)
	}
	std.Mode = resolveMode(std.Mode)
	if wrap != nil && len(args) > 0 && args[0] == "serve" {
		return serve(args[1:], std, wrap)
	}
	for _, tc := range treeCmds {
		if matchesTree(args, tc) {
			if code, refused := commandGuard(std.Mode, command{path: tc.path, kind: tc.kind}, std); refused {
				return code
			}
			if std.Mode == ModeHost && tc.kind == kindHostOnly {
				printInstanceHeader(std)
			}
			return dispatchTree(tc, args[len(tc.path):], std)
		}
	}
	for _, c := range commands {
		if len(args) >= len(c.path) && slices.Equal(args[:len(c.path)], c.path) {
			if code, refused := commandGuard(std.Mode, c, std); refused {
				return code
			}
			if std.Mode == ModeHost && c.kind == kindHostOnly {
				printInstanceHeader(std)
			}
			return c.run(args[len(c.path):], std)
		}
	}
	fmt.Fprintln(std.Err, usage)
	return ExitUsage
}

func fail(std IO, err error) int {
	fmt.Fprintf(std.Err, "sag: %v\n", err)
	return ExitFailure
}
