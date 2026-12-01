package credential

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

var ErrNoTerminal = errors.New("refuse aws sso login needs a terminal")

type RefreshDepOptions struct {
	CfgDir      string
	HomeDir     string
	Backend     secret.SecureStorage
	RunSSOLogin func(ctx context.Context, profile string, tty *os.File) error
	DepReloadFn func(ctx context.Context, name string, sec []byte) error
	Instance    instance.Names
	Out         io.Writer
	Err         io.Writer
}

func resolveRefreshDepInstance(opts RefreshDepOptions) instance.Names {
	if opts.Instance.Name == "" {
		return instance.Default()
	}
	return opts.Instance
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
	loggedIn := false
	if !found || !ssoTokenUsable(token, time.Now()) {
		if token, err = loginForDependency(ctx, name, dep.Profile, cacheDir, startUrl, ssoSession, tty, opts); err != nil {
			return err
		}
		loggedIn = true
	}

	err = storeDependencySecret(ctx, name, profile, token, opts)
	if loggedIn || !errors.Is(err, depstatus.ErrLoginRequired) {
		return err
	}
	if token, err = loginForDependency(ctx, name, dep.Profile, cacheDir, startUrl, ssoSession, tty, opts); err != nil {
		return err
	}
	return storeDependencySecret(ctx, name, profile, token, opts)
}

func loginForDependency(ctx context.Context, name, awsProfile, cacheDir, startUrl, ssoSession string, tty *os.File, opts RefreshDepOptions) (awssso.SSOSecret, error) {
	if err := opts.RunSSOLogin(ctx, awsProfile, tty); err != nil {
		if tty == nil {
			return awssso.SSOSecret{}, fmt.Errorf("refuse aws sso login: command exited %v; run sag credential refresh %s on a terminal", err, name)
		}
		return awssso.SSOSecret{}, fmt.Errorf("aws sso login: %w", err)
	}
	token, found := awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
	if !found {
		return awssso.SSOSecret{}, fmt.Errorf("aws sso login: cached token not found after login")
	}
	return token, nil
}

func storeDependencySecret(ctx context.Context, name string, profile map[string]string, token awssso.SSOSecret, opts RefreshDepOptions) error {
	ssoSec := awssso.BuildSecret(profile, token)

	data, err := json.Marshal(ssoSec)
	if err != nil {
		return fmt.Errorf("marshal sso secret: %w", err)
	}

	inst := resolveRefreshDepInstance(opts)
	secName := inst.DepSecret(name)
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

	if opts.DepReloadFn != nil {
		if err := opts.DepReloadFn(ctx, name, data); err != nil {
			if errors.Is(err, depstatus.ErrLoginRequired) {
				return fmt.Errorf("dependency %s: %w", name, err)
			}
			fmt.Fprintf(opts.Err, "warn reload dep %s: %v\n", name, err)
		}
	}

	return nil
}
