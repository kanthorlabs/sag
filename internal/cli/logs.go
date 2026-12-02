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

const logsAuditUsage = "usage: sag logs audit [--date <YYYY-MM-DD>] [--from <YYYY-MM-DD>] [--to <YYYY-MM-DD>]"

const logsAuditMaxDays = 366

func logsAuditNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag logs audit", flag.ContinueOnError)
	fs.String("date", "", "`YYYY-MM-DD` date (default: UTC today)")
	fs.String("from", "", "`YYYY-MM-DD` start of date range (inclusive)")
	fs.String("to", "", "`YYYY-MM-DD` end of date range (inclusive, default: UTC today)")
	return fs
}

func logsAuditRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, logsAuditUsage)
		return ExitUsage
	}
	days, usageErr := logsAuditDays(fs)
	if usageErr != "" {
		fmt.Fprintln(std.Err, usageErr)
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

	for _, day := range days {
		execArgs := []string{"exec", cfg.ResolveInstance().Container(), "sag", "audit", "read", "--date", day}
		if err := runPodmanStream(context.Background(), std.Out, std.Err, runner.Path, execArgs); err != nil {
			return fail(std, err)
		}
	}
	return ExitOK
}

func logsAuditDays(fs *flag.FlagSet) ([]string, string) {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["date"] && (set["from"] || set["to"]) {
		return nil, logsAuditUsage
	}
	if set["to"] && !set["from"] {
		return nil, logsAuditUsage
	}
	if !set["from"] {
		date := fs.Lookup("date").Value.String()
		if date == "" {
			date = utcToday()
		}
		if _, err := time.Parse(auditDateFormat, date); err != nil {
			return nil, invalidAuditDate(date)
		}
		return []string{date}, ""
	}

	fromText := fs.Lookup("from").Value.String()
	from, err := time.Parse(auditDateFormat, fromText)
	if err != nil {
		return nil, invalidAuditDate(fromText)
	}
	toText := fs.Lookup("to").Value.String()
	if toText == "" {
		toText = utcToday()
	}
	to, err := time.Parse(auditDateFormat, toText)
	if err != nil {
		return nil, invalidAuditDate(toText)
	}
	if from.After(to) {
		return nil, "sag: logs audit: --from is after --to"
	}
	if int(to.Sub(from).Hours()/24)+1 > logsAuditMaxDays {
		return nil, fmt.Sprintf("sag: logs audit: date range exceeds %d days", logsAuditMaxDays)
	}
	var days []string
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		days = append(days, d.Format(auditDateFormat))
	}
	return days, ""
}

func invalidAuditDate(value string) string {
	return fmt.Sprintf("sag: logs audit: invalid date %q: use YYYY-MM-DD", value)
}
