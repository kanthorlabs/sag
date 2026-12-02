package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/kanthorlabs/sag/internal/podman"
)

var runPodmanStream = func(ctx context.Context, out, errOut io.Writer, path string, args []string) error {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdout = out
	cmd.Stderr = errOut
	return cmd.Run()
}

var utcToday = func() string {
	return time.Now().UTC().Format("2006-01-02")
}

const logsDaemonUsage = "usage: sag logs daemon [--follow] [--since <duration>] [--tail <n>]"

func logsDaemonNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag logs daemon", flag.ContinueOnError)
	fs.Bool("follow", false, "stream logs until interrupted")
	fs.String("since", "", "`duration` to show logs from (e.g. 1h)")
	fs.String("tail", "", "`n` number of lines to show")
	return fs
}

func logsDaemonRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, logsDaemonUsage)
		return ExitUsage
	}

	cfg, release, err := buildCfgNoLockFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, errNotImplemented)
	}

	logsArgs := []string{"logs"}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "follow":
			if f.Value.String() == "true" {
				logsArgs = append(logsArgs, "--follow")
			}
		case "since":
			logsArgs = append(logsArgs, "--since", f.Value.String())
		case "tail":
			logsArgs = append(logsArgs, "--tail", f.Value.String())
		}
	})
	logsArgs = append(logsArgs, cfg.ResolveInstance().Container())

	if err := runPodmanStream(context.Background(), std.Out, std.Err, runner.Path, logsArgs); err != nil {
		return fail(std, err)
	}
	return ExitOK
}

const logsAuditUsage = "usage: sag logs audit [--date <YYYY-MM-DD>]"

func logsAuditNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag logs audit", flag.ContinueOnError)
	fs.String("date", "", "`YYYY-MM-DD` date (default: UTC today)")
	return fs
}

func logsAuditRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, logsAuditUsage)
		return ExitUsage
	}
	date := fs.Lookup("date").Value.String()
	if date == "" {
		date = utcToday()
	}
	if _, err := time.Parse(auditDateFormat, date); err != nil {
		fmt.Fprintf(std.Err, "sag: logs audit: invalid date %q: use YYYY-MM-DD\n", date)
		return ExitUsage
	}

	cfg, release, err := buildCfgNoLockFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, errNotImplemented)
	}

	execArgs := []string{"exec", cfg.ResolveInstance().Container(), "sag", "audit", "read", "--date", date}

	if err := runPodmanStream(context.Background(), std.Out, std.Err, runner.Path, execArgs); err != nil {
		return fail(std, err)
	}
	return ExitOK
}
