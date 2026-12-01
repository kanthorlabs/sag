package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
)

func credentialCopyAWS(args []string, std IO) int {
	if len(args) < 2 {
		fmt.Fprintln(std.Err, "usage: sag credential copy-aws <old-name> <new-name> [--label <k>=<v>]...")
		return ExitUsage
	}
	oldName := args[0]
	newName := args[1]
	args = args[2:]

	fs := flag.NewFlagSet("credential copy-aws", flag.ContinueOnError)
	fs.SetOutput(std.Err)
	var labels multiFlag
	fs.Var(&labels, "label", "label k=v (repeatable)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(std.Err, "usage: sag credential copy-aws <old-name> <new-name> [--label <k>=<v>]...")
		return ExitUsage
	}

	cfg, err := config.Load(paths.Config)
	if err != nil {
		return fail(std, err)
	}
	if cfg.Storage.AWS.Region == "" {
		fmt.Fprintln(std.Err, "sag: credential copy-aws: storage.aws is not configured")
		return ExitFailure
	}

	backend, err := containerAWSBackend(context.Background(), cfg, scrub.New(nil))
	if err != nil {
		return fail(std, err)
	}

	ctx := context.Background()
	cred, err := backend.Load(ctx, oldName)
	if err != nil {
		return fail(std, fmt.Errorf("load %s: %w", oldName, err))
	}

	lblMap := make(map[string]string, len(labels))
	for _, kv := range labels {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			fmt.Fprintf(std.Err, "sag: credential copy-aws: bad --label %q; want k=v\n", kv)
			return ExitUsage
		}
		lblMap[k] = v
	}

	if err := backend.Put(ctx, newName, cred, lblMap); err != nil {
		if err == secret.ErrExists {
			fmt.Fprintf(std.Err, "sag: credential copy-aws: %s already exists\n", newName)
			return ExitFailure
		}
		return fail(std, fmt.Errorf("put %s: %w", newName, err))
	}
	fmt.Fprintf(std.Out, "ok %s\n", newName)
	return ExitOK
}
