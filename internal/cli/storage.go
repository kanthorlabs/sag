package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/prompt"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const storageLoginUsage = "usage: sag storage login [--static]"

func storageLogin(args []string, std IO) int {
	fs := flag.NewFlagSet("storage login", flag.ContinueOnError)
	fs.SetOutput(std.Err)
	static := fs.Bool("static", false, "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(std.Err, storageLoginUsage)
		return ExitUsage
	}

	cfg, release, err := buildCfgFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, fmt.Errorf("internal: unexpected podman command type"))
	}

	backend := secretpodman.New(runner)

	if *static {
		tty, err := openTTY()
		if err != nil {
			fmt.Fprintf(std.Err, "sag: storage login: open /dev/tty: %v\n", err)
			return ExitRefusal
		}
		defer tty.Close()

		opts := credential.StorageStaticLoginOptions{
			CfgDir:  cfg.CfgDir,
			Backend: backend,
			ReadKey: func(label string) (string, error) {
				cred, err := prompt.ReadHidden(tty, label+" (input hidden): ")
				if err != nil {
					return "", err
				}
				return strings.TrimSpace(string(cred.Reveal())), nil
			},
			ContainerRun: func(ctx context.Context) (bool, error) {
				out, err := runner.Run(ctx, nil, "container", "inspect", "--format", "{{.State.Running}}", cfg.ResolveInstance().Container())
				if err != nil {
					return false, nil
				}
				return strings.TrimSpace(string(out)) == "true", nil
			},
			ServiceStart: func(ctx context.Context, out io.Writer) error {
				return startFn(ctx, cfg, stepline.New(out))
			},
			StorageCheck: func(ctx context.Context, out io.Writer) error {
				_, err := runner.Run(ctx, nil, "exec", cfg.ResolveInstance().Container(), "sag", "storage", "check")
				if err != nil {
					fmt.Fprintln(out, "fail storage aws")
					return err
				}
				fmt.Fprintln(out, "ok storage aws")
				return nil
			},
			Out: std.Out,
			Err: std.Err,
		}
		if err := credential.StorageLoginStatic(context.Background(), opts); err != nil {
			return fail(std, err)
		}
		return ExitOK
	}

	var tty *os.File
	ttyFile, ttyErr := openTTY()
	if ttyErr == nil {
		tty = ttyFile
		defer tty.Close()
	}

	home, err := userHomeDir()
	if err != nil {
		return fail(std, err)
	}

	opts := credential.StorageLoginOptions{
		CfgDir:  cfg.CfgDir,
		HomeDir: home,
		Backend: backend,
		RunSSOLogin: func(ctx context.Context, profile string, t *os.File) error {
			return runSSOLogin(ctx, profile, t)
		},
		ContainerRun: func(ctx context.Context) (bool, error) {
			out, err := runner.Run(ctx, nil, "container", "inspect", "--format", "{{.State.Running}}", cfg.ResolveInstance().Container())
			if err != nil {
				return false, nil
			}
			return strings.TrimSpace(string(out)) == "true", nil
		},
		ServiceStart: func(ctx context.Context, out io.Writer) error {
			return startFn(ctx, cfg, stepline.New(out))
		},
		StorageCheck: func(ctx context.Context, out io.Writer) error {
			_, err := runner.Run(ctx, nil, "exec", cfg.ResolveInstance().Container(), "sag", "storage", "check")
			if err != nil {
				fmt.Fprintln(out, "fail storage aws")
				return err
			}
			fmt.Fprintln(out, "ok storage aws")
			return nil
		},
		Out: std.Out,
		Err: std.Err,
	}

	if err := credential.StorageLoginProfile(context.Background(), tty, opts); err != nil {
		if errors.Is(err, credential.ErrStorageNoTerminal) {
			fmt.Fprintf(std.Err, "sag: %v\n", err)
			return ExitRefusal
		}
		return fail(std, err)
	}
	return ExitOK
}
