package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
)

const dependencyDeleteUsage = "usage: sag dependency delete <name>"

func dependencyDeleteRun(_ *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, dependencyDeleteUsage)
		return ExitUsage
	}
	name := positionals[0]

	tty, err := openTTY()
	if err != nil {
		fmt.Fprintf(std.Err, "sag: open /dev/tty: %v\n", err)
		return ExitRefusal
	}
	defer tty.Close()

	cfg, release, err := buildCfgFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, errors.New("internal: unexpected podman command type"))
	}

	podmanBackend := secretpodman.New(runner)

	sagCfg, loadErr := loadSAGConfig(cfg.CfgDir)
	if loadErr == nil {
		if _, isDep := sagCfg.Dependencies[name]; !isDep {
			fmt.Fprintf(std.Err, "sag: dependency %s not found\n", name)
			return ExitFailure
		}
	}

	depOpts := credential.DeleteDepOptions{
		CfgDir:   cfg.CfgDir,
		Backend:  podmanBackend,
		Instance: cfg.ResolveInstance(),
		Out:      std.Out,
		Err:      std.Err,
	}
	err = credential.DeleteDependency(context.Background(), name, tty, depOpts)
	if err == nil {
		return ExitOK
	}
	if errors.Is(err, credential.ErrDeleteWrongName) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	return fail(std, err)
}
