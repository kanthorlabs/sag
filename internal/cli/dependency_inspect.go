package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"github.com/kanthorlabs/sag/internal/podman"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
)

const dependencyInspectUsage = "usage: sag dependency inspect <name> [--json]"

func dependencyInspectNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag dependency inspect", flag.ContinueOnError)
	fs.Bool("json", false, "output JSON")
	return fs
}

func dependencyInspectRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, dependencyInspectUsage)
		return ExitUsage
	}
	name := positionals[0]
	jsonOut := fs.Lookup("json").Value.String() == "true"

	cfg, release, err := buildCfgNoLockFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, errors.New("internal: unexpected podman command type"))
	}

	depEntry, err := lookupDepEntry(context.Background(), name, cfg.CfgDir, secretpodman.New(runner), runner, std.Err, cfg.ResolveInstance())
	if err != nil {
		fmt.Fprintf(std.Err, "sag: dependency %s not found\n", name)
		return ExitFailure
	}

	if jsonOut {
		out, merr := json.Marshal(depEntry)
		if merr != nil {
			return fail(std, merr)
		}
		fmt.Fprintln(std.Out, string(out))
		return ExitOK
	}
	printDepInspect(std.Out, depEntry)
	return ExitOK
}
