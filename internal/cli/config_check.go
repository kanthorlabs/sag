package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret"
)

const configCheckUsage = "usage: sag config check [--config <path>]"

func configCheckNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag config check", flag.ContinueOnError)
	fs.String("config", paths.Config, "`path` to the config file")
	return fs
}

func configCheckRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, configCheckUsage)
		return ExitUsage
	}
	configPath := fs.Lookup("config").Value.String()

	var configExplicit bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configExplicit = true
		}
	})

	if !configExplicit && std.Mode == ModeHost {
		resolved, err := resolveHostConfigPathFn()
		if err != nil {
			return fail(std, err)
		}
		configPath = resolved
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		return fail(std, err)
	}
	if err := checkKinds(cfg); err != nil {
		return fail(std, err)
	}
	if err := checkSecretFiles(cfg); err != nil {
		return fail(std, err)
	}
	fmt.Fprintln(std.Out, "config ok")
	return ExitOK
}

func checkKinds(cfg *config.Config) error {
	for _, name := range slices.Sorted(maps.Keys(cfg.Resources)) {
		kind := cfg.Resources[name].Kind
		if _, ok := core.Lookup(kind); !ok {
			return fmt.Errorf("config: resources.%s.kind: %q is not a registered adapter kind", name, kind)
		}
	}
	return nil
}

func checkSecretFiles(cfg *config.Config) error {
	if _, err := os.Stat(paths.Secrets); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	for _, name := range append(cfg.SecretNames(), cfg.Instance.MasterKeySecret()) {
		if err := secret.CheckFile(filepath.Join(paths.Secrets, name), paths.SecretUID); err != nil {
			return fmt.Errorf("secret %s: %w", name, err)
		}
	}
	return nil
}
