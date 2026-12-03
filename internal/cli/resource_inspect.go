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

var runCredentialInspect = credential.Inspect

const resourceInspectUsage = "usage: sag resource inspect <name> [--json]"

func resourceInspectNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag resource inspect", flag.ContinueOnError)
	fs.Bool("json", false, "output JSON")
	return fs
}

func resourceInspectRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, resourceInspectUsage)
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

	awsBackend, err := loadAWSBackend(cfg.CfgDir)
	if err != nil {
		return fail(std, err)
	}

	opts := credential.InspectOptions{
		SAGYaml:    filepath.Join(cfg.CfgDir, "sag.yaml"),
		Backend:    secretpodman.New(runner),
		AWSBackend: awsBackend,
		Podman:     runner,
		Stderr:     std.Err,
		Instance:   cfg.ResolveInstance(),
	}

	entry, err := runCredentialInspect(context.Background(), name, opts)
	if err != nil {
		if errors.Is(err, credential.ErrResourceNotFound) {
			fmt.Fprintf(std.Err, "sag: resource %s not found\n", name)
			return ExitFailure
		}
		return fail(std, err)
	}

	if jsonOut {
		out, err := json.Marshal(entry)
		if err != nil {
			return fail(std, err)
		}
		fmt.Fprintln(std.Out, string(out))
		return ExitOK
	}

	printResourceBlock(std.Out, entry, true)
	return ExitOK
}
