package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/scrub"
)

const storageCheckTimeout = 30 * time.Second

func storageCheck(args []string, std IO) int {
	if len(args) != 0 {
		fmt.Fprintln(std.Err, "usage: sag storage check")
		return ExitUsage
	}

	cfg, err := config.Load(paths.Config)
	if err != nil {
		return fail(std, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), storageCheckTimeout)
	defer cancel()

	if cfg.Storage.AWS.Profile == "" && cfg.Storage.AWS.Credentials == "" {
		fmt.Fprintln(std.Out, "ok storage aws")
		return ExitOK
	}

	scrubber := scrub.New(nil)
	backend, err := containerAWSBackend(ctx, cfg, scrubber)
	if err != nil {
		fmt.Fprintf(std.Out, "fail storage aws\n")
		fmt.Fprintf(std.Err, "sag: storage check: %s\n", scrubber.String(err.Error()))
		return ExitFailure
	}

	if err := backend.Check(ctx); err != nil {
		fmt.Fprintf(std.Out, "fail storage aws\n")
		fmt.Fprintf(std.Err, "sag: storage check: %s\n", scrubber.String(err.Error()))
		return ExitFailure
	}
	fmt.Fprintln(std.Out, "ok storage aws")
	return ExitOK
}
