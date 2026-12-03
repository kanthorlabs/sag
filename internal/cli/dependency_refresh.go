package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
)

func dependencyRefreshNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag dependency refresh", flag.ContinueOnError)
	fs.Bool("expired", false, "refresh all expired tokens")
	fs.Bool("quiet", false, "suppress stdout output")
	fs.Bool("detach", false, "detach the refresh process")
	return fs
}

func dependencyRefreshRun(fs *flag.FlagSet, positionals []string, std IO) int {
	expired := fs.Lookup("expired").Value.String() == "true"
	quiet := fs.Lookup("quiet").Value.String() == "true"
	detach := fs.Lookup("detach").Value.String() == "true"

	if !expired && len(positionals) == 0 {
		fmt.Fprintln(std.Err, "usage: sag dependency refresh <dep>")
		fmt.Fprintln(std.Err, "       sag dependency refresh --expired [--quiet] [--detach]")
		if quiet {
			return ExitFailure
		}
		return ExitUsage
	}

	if expired && detach {
		cfg, release, err := buildCfgNoLockFn()
		if err != nil {
			return fail(std, err)
		}
		release()
		if err := credential.DetachRefresh(credential.DetachOptions{CfgDir: cfg.CfgDir}); err != nil {
			return fail(std, err)
		}
		return ExitOK
	}

	build := buildCfgFn
	if expired {
		build = buildCfgNoLockFn
	}
	cfg, release, err := build()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, errors.New("internal: unexpected podman command type"))
	}

	home, err := userHomeDir()
	if err != nil {
		return fail(std, err)
	}

	var tty *os.File
	ttyFile, ttyErr := openTTY()
	if ttyErr == nil {
		tty = ttyFile
		defer tty.Close()
	}

	if expired {
		sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		expiredOpts := credential.RefreshExpiredOptions{
			CfgDir:         cfg.CfgDir,
			HomeDir:        home,
			Backend:        secretpodman.New(runner),
			Quiet:          quiet,
			DepReloadFn:    makeDepReloadFn(runner, cfg.ResolveInstance()),
			DaemonStatusFn: makeDaemonStatusFn(runner, cfg.ResolveInstance()),
			Instance:       cfg.ResolveInstance(),
			Out:            std.Out,
			Err:            std.Err,
		}
		err = credential.RefreshExpired(sigCtx, tty, expiredOpts)
		code := ExitOK
		if err != nil {
			msg := err.Error()
			if len(msg) >= 6 && msg[:6] == "refuse" {
				fmt.Fprintf(std.Err, "sag: %v\n", err)
				code = ExitRefusal
			} else {
				code = fail(std, err)
			}
		}
		return code
	}

	name := positionals[0]
	opts := credential.RefreshDepOptions{
		CfgDir:  cfg.CfgDir,
		HomeDir: home,
		Backend: secretpodman.New(runner),
		RunSSOLogin: func(ctx context.Context, profile string, t *os.File) error {
			return runSSOLogin(ctx, profile, t)
		},
		DepReloadFn: makeDepReloadFn(runner, cfg.ResolveInstance()),
		Instance:    cfg.ResolveInstance(),
		Out:         std.Out,
		Err:         std.Err,
	}

	err = credential.RefreshDependency(context.Background(), name, tty, opts)
	if err == nil {
		return ExitOK
	}
	msg := err.Error()
	if len(msg) >= 6 && msg[:6] == "refuse" {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	return fail(std, err)
}

func runSSOLogin(ctx context.Context, profile string, tty *os.File) error {
	return credential.RunSSOLogin(ctx, profile, tty)
}
