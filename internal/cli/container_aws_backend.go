package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/daemon"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssm"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
	"github.com/kanthorlabs/sag/internal/storagesecret"
)

func containerAWSBackend(ctx context.Context, cfg *config.Config, scrubber scrub.Scrubber) (*awssm.Backend, error) {
	switch {
	case cfg.Storage.AWS.Profile != "":
		raw, err := os.ReadFile(filepath.Join(paths.Secrets, storagesecret.SecretName))
		if err != nil {
			return nil, err
		}
		var ssoSec awssso.SSOSecret
		if err := json.Unmarshal(raw, &ssoSec); err != nil {
			return nil, err
		}
		if ssoSec.AccessToken != "" {
			scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-access", []byte(ssoSec.AccessToken)))
		}
		provider := awssso.NewProvider(ssoSec, func(v string) {
			scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-tok", []byte(v)))
		}, awssso.SSOEndpointOptions{})
		return daemon.NewSSOBackend(cfg.Storage.AWS.Region, provider), nil
	case cfg.Storage.AWS.Credentials != "":
		return awssm.NewDaemon(ctx, cfg.Storage.AWS.Region, string(cfg.Storage.AWS.Credentials))
	default:
		return awssm.NewFromRegion(ctx, cfg.Storage.AWS.Region)
	}
}
