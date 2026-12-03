package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/secret"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const resourceDeleteUsage = "usage: sag resource delete <name>"

func resourceDeleteRun(_ *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, resourceDeleteUsage)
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

	awsBackend, err := loadAWSBackend(cfg.CfgDir)
	if err != nil {
		return fail(std, err)
	}

	podmanBackend := secretpodman.New(runner)

	sagCfg, loadErr := loadSAGConfig(cfg.CfgDir)
	if loadErr == nil {
		if _, isDep := sagCfg.Dependencies[name]; isDep {
			fmt.Fprintf(std.Err, "sag: resource %s not found\n", name)
			return ExitFailure
		}
	}

	groupStorages := map[string]secret.GroupStorage{}
	if sagCfg != nil {
		for gname, g := range sagCfg.Storage.Groups {
			if g.Backend == "podman" {
				groupStorages[gname] = secretpodman.NewGroup(runner)
			} else if awsBackend != nil {
				if gs, ok := awsBackend.(secret.GroupStorage); ok {
					groupStorages[gname] = gs
				}
			}
		}
	}

	opts := credential.DeleteOptions{
		CfgDir:        cfg.CfgDir,
		Backend:       podmanBackend,
		AWSBackend:    awsBackend,
		GroupStorages: groupStorages,
		Podman:        cfg.Podman,
		ServiceStart: func(ctx context.Context, out io.Writer) error {
			return startFn(ctx, cfg, stepline.New(out))
		},
		Out:      std.Out,
		Err:      std.Err,
		Image:    cfg.Image,
		Instance: cfg.ResolveInstance(),
	}

	err = credential.Delete(context.Background(), name, tty, opts)
	if err == nil {
		return ExitOK
	}
	if errors.Is(err, credential.ErrDeleteWrongName) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	if errors.Is(err, prompt.ErrNoTerminal) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	return fail(std, err)
}
