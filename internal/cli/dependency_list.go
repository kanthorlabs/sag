package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
)

const dependencyListUsage = "usage: sag dependency list [--json]"

func dependencyListNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag dependency list", flag.ContinueOnError)
	fs.Bool("json", false, "output JSON")
	return fs
}

func dependencyListRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, dependencyListUsage)
		return ExitUsage
	}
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

	podmanBackend := secretpodman.New(runner)

	depOpts := credential.ListDepsOptions{
		SAGYaml: filepath.Join(cfg.CfgDir, "sag.yaml"),
		Backend: podmanBackend,
	}
	deps, err := runListDeps(context.Background(), depOpts)
	if err != nil {
		return fail(std, err)
	}

	if len(deps) > 0 {
		states := fetchDepStatesFn(context.Background(), runner, std.Err, cfg.ResolveInstance())
		for i, d := range deps {
			if s, ok := states[d.Name]; ok {
				deps[i].State = s
			}
		}
	}

	if jsonOut {
		out, err := json.Marshal(map[string]any{
			"dependencies": deps,
		})
		if err != nil {
			return fail(std, err)
		}
		fmt.Fprintln(std.Out, string(out))
		return ExitOK
	}

	if len(deps) == 0 {
		fmt.Fprintln(std.Out, "no dependencies")
		return ExitOK
	}
	printDepTable(std.Out, deps)
	return ExitOK
}
