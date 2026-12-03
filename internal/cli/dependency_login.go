package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/kanthorlabs/sag/internal/credential"
)

const dependencyLoginUsage = "usage: sag dependency login aws/<profile> -- <argv>..."

func dependencyLoginNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag dependency login", flag.ContinueOnError)
	fs.Bool("default", false, "restore the default login command")
	return fs
}

func dependencyLoginDispatch(tc treeCmd, args []string, std IO) int {
	hasSep := false
	sepIdx := -1
	for i, a := range args {
		if a == "--" {
			hasSep = true
			sepIdx = i
			break
		}
	}

	flagArgs := args
	var afterSep []string
	if hasSep {
		flagArgs = args[:sepIdx]
		afterSep = args[sepIdx+1:]
	}

	fs := tc.newFlags()
	fs.SetOutput(io.Discard)
	positionals, err := parseInterspersed(fs, flagArgs)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			renderHelp(tc, std.Out)
			return ExitOK
		}
		fmt.Fprintln(std.Err, synopsisLine(tc))
		return ExitUsage
	}

	return dependencyLoginRun(fs, positionals, hasSep, afterSep, std)
}

func dependencyLoginRun(fs *flag.FlagSet, positionals []string, hasSep bool, argv []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, dependencyLoginUsage)
		return ExitUsage
	}
	key := positionals[0]
	useDefault := fs.Lookup("default").Value.String() == "true"

	if useDefault {
		cfg, release, err := buildCfgFn()
		if err != nil {
			return fail(std, err)
		}
		defer release()
		if err := credential.RemoveLogin(context.Background(), key, cfg.CfgDir); err != nil {
			return fail(std, err)
		}
		fmt.Fprintf(std.Out, "ok login %s default\n", key)
		return ExitOK
	}

	if !hasSep {
		fmt.Fprintln(std.Err, dependencyLoginUsage)
		return ExitUsage
	}

	if len(argv) == 0 {
		fmt.Fprintln(std.Err, dependencyLoginUsage)
		return ExitUsage
	}

	cfg, release, err := buildCfgFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	if err := credential.RegisterLogin(context.Background(), key, argv, cfg.CfgDir); err != nil {
		return fail(std, err)
	}
	fmt.Fprintf(std.Out, "ok login %s\n", key)
	return ExitOK
}
