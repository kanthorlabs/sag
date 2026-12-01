package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
)

const (
	resourceTestUsage      = "usage: sag resource test <name>|--all"
	preflightFailedCause   = "preflight failed"
	resultPassedFormat     = "result: resource %s passed preflight\n"
	resultRefusedFormat    = "result: resource %s refused by preflight\n"
	resultFailedFormat     = "result: resource %s preflight failed: %s\n"
	checkPassed            = "pass"
	checkFailed            = "FAIL"
	resourceTestAllTimeout = 60 * time.Second
)

var loadResourceNames = func() ([]string, error) {
	cfg, err := config.Load(paths.Config)
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(cfg.Resources)), nil
}

func resourceTest(args []string, std IO) int {
	if std.Mode == ModeHost {
		return hostResourceTest(args, std)
	}
	if len(args) == 1 && args[0] == "--all" {
		return resourceTestAll(std)
	}
	if len(args) != 1 {
		fmt.Fprintln(std.Err, resourceTestUsage)
		return ExitUsage
	}
	name := args[0]
	outcome := runPreflight(context.Background(), name)
	if outcome.loadErr != nil {
		return fail(std, outcome.loadErr)
	}
	if outcome.cause != "" {
		fmt.Fprintf(std.Out, resultFailedFormat, name, outcome.cause)
		return ExitFailure
	}
	printReport(std.Out, outcome.report)
	if !outcome.report.Passed {
		fmt.Fprintf(std.Out, resultRefusedFormat, name)
		return ExitFailure
	}
	fmt.Fprintf(std.Out, resultPassedFormat, name)
	return ExitOK
}

func resourceTestAll(std IO) int {
	names, err := loadResourceNames()
	if err != nil {
		return fail(std, err)
	}
	if len(names) == 0 {
		fmt.Fprintln(std.Out, "result: 0 resources")
		return ExitOK
	}
	passed := 0
	failed := 0
	for _, name := range names {
		if testOneResource(name, std.Out) {
			passed++
		} else {
			failed++
		}
	}
	fmt.Fprintf(std.Out, "result: %d passed, %d failed of %d resources\n", passed, failed, len(names))
	if failed > 0 {
		return ExitFailure
	}
	return ExitOK
}

type preflightOutcome struct {
	report  core.PreflightReport
	loadErr error
	cause   string
}

func runPreflight(ctx context.Context, name string) preflightOutcome {
	target, err := loadResource(name)
	if err != nil {
		return preflightOutcome{loadErr: err}
	}
	if target.Closer != nil {
		defer target.Closer()
	}
	res, err := target.Adapter.Open(ctx, target.Config, target.Cred)
	if err != nil {
		return preflightOutcome{cause: err.Error()}
	}
	defer res.Close()
	report, err := res.Preflight(ctx)
	if err != nil {
		return preflightOutcome{cause: preflightFailure(err)}
	}
	return preflightOutcome{report: report}
}

func testOneResource(name string, out io.Writer) bool {
	ctx, cancel := context.WithTimeout(context.Background(), resourceTestAllTimeout)
	defer cancel()
	outcome := runPreflight(ctx, name)
	if outcome.loadErr != nil {
		fmt.Fprintf(out, "fail resource %s: %s\n", name, outcome.loadErr)
		return false
	}
	if outcome.cause != "" {
		fmt.Fprintf(out, "fail resource %s: %s\n", name, outcome.cause)
		return false
	}
	if !outcome.report.Passed {
		for _, c := range outcome.report.Checks {
			if !c.Passed {
				fmt.Fprintf(out, "check %s: %s: %q\n", c.Name, checkFailed, c.Detail)
			}
		}
		fmt.Fprintf(out, "fail resource %s: refused by preflight\n", name)
		return false
	}
	fmt.Fprintf(out, "ok resource %s\n", name)
	return true
}

func printReport(w io.Writer, report core.PreflightReport) {
	for _, c := range report.Checks {
		status := checkFailed
		if c.Passed {
			status = checkPassed
		}
		fmt.Fprintf(w, "check %s: %s: %q\n", c.Name, status, c.Detail)
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(w, "warning: %s\n", warning)
	}
	if report.Hint != "" {
		fmt.Fprintf(w, "hint: %q\n", report.Hint)
	}
}

func preflightFailure(err error) string {
	var coreErr *core.Error
	if errors.As(err, &coreErr) {
		return coreErr.Error()
	}
	return preflightFailedCause
}
