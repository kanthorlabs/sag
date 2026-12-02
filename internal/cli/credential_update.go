package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/image"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/secret"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const resourceTestTimeout = 60 * time.Second

func credentialUpdateNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag credential update", flag.ContinueOnError)
	fs.String("via", "", "set dependency for this resource")
	fs.Bool("no-via", false, "clear the via dependency")
	fs.Var(new(multiFlag), "agent", "agent sub (repeatable)")
	fs.String("description", "", "resource description")
	fs.String("rename", "", "new resource name")
	return fs
}

func credentialUpdateRun(fs *flag.FlagSet, positionals []string, std IO) int {
	const credentialUpdateUsage = "usage: sag credential update <name> [--via <dep> | --no-via] [--agent <sub>]... [--description <text>] [--rename <new>]"

	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, credentialUpdateUsage)
		return ExitUsage
	}
	name := positionals[0]

	via := fs.Lookup("via").Value.String()
	noVia := fs.Lookup("no-via").Value.String() == "true"
	agents := []string(*fs.Lookup("agent").Value.(*multiFlag))
	description := fs.Lookup("description").Value.String()
	rename := fs.Lookup("rename").Value.String()

	var descSet bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "description" {
			descSet = true
		}
	})

	hasVia := via != ""
	hasNoVia := noVia
	hasAgents := len(agents) > 0
	hasRename := rename != ""

	if hasVia && hasNoVia {
		fmt.Fprintln(std.Err, "sag: credential update: --via and --no-via are mutually exclusive")
		return ExitUsage
	}
	if !hasVia && !hasNoVia && !hasAgents && !descSet && !hasRename {
		fmt.Fprintln(std.Err, credentialUpdateUsage)
		return ExitUsage
	}
	if hasAgents {
		if err := credential.ValidateAgents(agents); err != nil {
			fmt.Fprintf(std.Err, "sag: credential update: %v\n", err)
			return ExitUsage
		}
	}
	if hasRename {
		if err := credential.ValidateUpdateName(rename); err != nil {
			fmt.Fprintf(std.Err, "sag: credential update: %v\n", err)
			return ExitUsage
		}
	}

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

	sagCfg, loadSAGErr := loadSAGConfig(cfg.CfgDir)

	groupStorageFn := func(group string) secret.GroupStorage {
		if loadSAGErr != nil || sagCfg == nil {
			return nil
		}
		g, ok := sagCfg.Storage.Groups[group]
		if !ok {
			return nil
		}
		if g.Backend == "podman" {
			return secretpodman.NewGroup(runner)
		}
		if awsBackend != nil {
			if gs, ok2 := awsBackend.(secret.GroupStorage); ok2 {
				return gs
			}
		}
		return nil
	}

	imageRef, _ := image.Reference()

	opts := credential.UpdateOptions{
		Name:         name,
		Via:          via,
		NoVia:        noVia,
		Agents:       agents,
		HasAgents:    hasAgents,
		Description:  description,
		HasDesc:      descSet,
		Rename:       rename,
		CfgDir:       cfg.CfgDir,
		Backend:      podmanBackend,
		AWSBackend:   awsBackend,
		GroupStorage: groupStorageFn,
		Image:        imageRef,
		Instance:     cfg.ResolveInstance(),
		ServiceStart: func(ctx context.Context, out io.Writer) error {
			return startFn(ctx, cfg, stepline.New(out))
		},
		PodmanExec: func(ctx context.Context, cmdArgs ...string) error {
			execCtx, cancel := context.WithTimeout(ctx, resourceTestTimeout)
			defer cancel()
			_, runErr := runner.Run(execCtx, nil, cmdArgs...)
			return containerExecError(runErr)
		},
		PipeCopy: func(ctx context.Context, catArgs []string, createArgs []string) error {
			return pipeCopySecret(ctx, runner.Path, catArgs, createArgs)
		},
		OpenTTY: openTTY,
		Out:     std.Out,
		Err:     std.Err,
	}

	err = credential.Update(context.Background(), opts)
	if err == nil {
		return ExitOK
	}
	if errors.Is(err, prompt.ErrNoTerminal) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	if errors.Is(err, credential.ErrDeleteWrongName) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	return fail(std, err)
}

func pipeCopySecret(ctx context.Context, podmanPath string, catArgs, createArgs []string) error {
	r, w, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("pipe: %w", err)
	}

	catCmd := exec.CommandContext(ctx, podmanPath, catArgs...)
	catCmd.Stdout = w

	createCmd := exec.CommandContext(ctx, podmanPath, createArgs...)
	createCmd.Stdin = r

	if err := catCmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return fmt.Errorf("start cat: %w", err)
	}
	if err := createCmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		_ = catCmd.Process.Kill()
		return fmt.Errorf("start create: %w", err)
	}

	_ = w.Close()

	catErr := catCmd.Wait()
	_ = r.Close()
	createErr := createCmd.Wait()

	if catErr != nil {
		return fmt.Errorf("secret cat: %w", catErr)
	}
	if createErr != nil {
		return fmt.Errorf("secret create: %w", createErr)
	}
	return nil
}

func containerExecError(err error) error {
	var re *podman.RunError
	if !errors.As(err, &re) {
		return err
	}
	if re.Stderr != "" {
		return errors.New(containerErrorText(re.Stderr))
	}
	if re.Stdout != "" {
		return errors.New(containerErrorText(re.Stdout))
	}
	return err
}
