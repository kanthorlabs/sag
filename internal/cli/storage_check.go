package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/daemon"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssm"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
	"github.com/kanthorlabs/sag/internal/storagesecret"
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

	var backend *awssm.Backend
	scrubber := scrub.New(nil)

	switch {
	case cfg.Storage.AWS.Profile != "":
		raw, err := os.ReadFile(filepath.Join(paths.Secrets, storagesecret.SecretName))
		if err != nil {
			fmt.Fprintf(std.Out, "fail storage aws\n")
			fmt.Fprintf(std.Err, "sag: storage check: %s\n", scrubber.String(err.Error()))
			return ExitFailure
		}
		var ssoSec awssso.SSOSecret
		if err := json.Unmarshal(raw, &ssoSec); err != nil {
			fmt.Fprintf(std.Out, "fail storage aws\n")
			fmt.Fprintf(std.Err, "sag: storage check: %s\n", scrubber.String(err.Error()))
			return ExitFailure
		}
		if ssoSec.AccessToken != "" {
			scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-access", []byte(ssoSec.AccessToken)))
		}
		provider := awssso.NewProvider(ssoSec, func(v string) {
			scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-tok", []byte(v)))
		}, awssso.SSOEndpointOptions{})
		backend = daemon.NewSSOBackend(cfg.Storage.AWS.Region, provider)
	case cfg.Storage.AWS.Credentials != "":
		b, err := awssm.NewDaemon(ctx, cfg.Storage.AWS.Region, string(cfg.Storage.AWS.Credentials))
		if err != nil {
			fmt.Fprintf(std.Out, "fail storage aws\n")
			fmt.Fprintf(std.Err, "sag: storage check: %s\n", scrubber.String(err.Error()))
			return ExitFailure
		}
		backend = b
	default:
		fmt.Fprintln(std.Out, "ok storage aws")
		return ExitOK
	}

	if err := backend.Check(ctx); err != nil {
		fmt.Fprintf(std.Out, "fail storage aws\n")
		fmt.Fprintf(std.Err, "sag: storage check: %s\n", scrubber.String(err.Error()))
		return ExitFailure
	}
	fmt.Fprintln(std.Out, "ok storage aws")
	return ExitOK
}
