package credential

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

var ErrNoTerminal = errors.New("refuse aws sso login needs a terminal")

type RefreshDepOptions struct {
	CfgDir         string
	HomeDir        string
	Backend        secret.SecureStorage
	RunSSOLogin    func(ctx context.Context, profile string, tty *os.File) error
	ServiceRestart func(ctx context.Context, out io.Writer) error
	Out            io.Writer
	Err            io.Writer
}

func RefreshDependency(ctx context.Context, name string, tty *os.File, opts RefreshDepOptions) error {
	cfg, err := loadSAGConfig(opts.CfgDir)
	if err != nil {
		return err
	}

	dep, exists := cfg.Dependencies[name]
	if !exists || dep.Kind != "aws-ssm" {
		return fmt.Errorf("dependency %s: not found", name)
	}

	configPath := filepath.Join(opts.HomeDir, ".aws", "config")
	profile, err := awssso.ParseAWSConfig(configPath, dep.Profile)
	if err != nil {
		return err
	}

	cacheDir := filepath.Join(opts.HomeDir, ".aws", "sso", "cache")
	startUrl := profile["sso_start_url"]
	ssoSession := profile["sso_session"]

	token, found := awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
	if !found || awssso.TokenExpired(token.ExpiresAt) {
		if tty == nil {
			return fmt.Errorf("refuse aws sso login needs a terminal; run sag credential refresh %s on a terminal", name)
		}
		if err := opts.RunSSOLogin(ctx, dep.Profile, tty); err != nil {
			return fmt.Errorf("aws sso login: %w", err)
		}
		token, found = awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
		if !found {
			return fmt.Errorf("aws sso login: cached token not found after login")
		}
	}

	ssoSec := awssso.BuildSecret(profile, token)

	data, err := json.Marshal(ssoSec)
	if err != nil {
		return fmt.Errorf("marshal sso secret: %w", err)
	}

	secName := "sag-dep-" + name + ".sso"
	cred := secret.NewCredential(secName, data)

	if err := opts.Backend.Put(ctx, secName, cred, map[string]string{"sag.dep": name}); err != nil {
		if !errors.Is(err, secret.ErrExists) {
			return fmt.Errorf("write secret %s: %w", secName, err)
		}
		if err := opts.Backend.Delete(ctx, secName); err != nil {
			return fmt.Errorf("replace secret %s: delete: %w", secName, err)
		}
		if err := opts.Backend.Put(ctx, secName, cred, map[string]string{"sag.dep": name}); err != nil {
			return fmt.Errorf("replace secret %s: put: %w", secName, err)
		}
	}

	fmt.Fprintf(opts.Out, "ok dependency %s secret %s\n", name, secName)

	if opts.ServiceRestart != nil {
		if err := opts.ServiceRestart(ctx, opts.Out); err != nil {
			return fmt.Errorf("restart: %w", err)
		}
	}
	fmt.Fprintf(opts.Out, "ok sag restart\n")

	return nil
}
