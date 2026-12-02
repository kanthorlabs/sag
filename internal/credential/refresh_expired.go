package credential

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/hoststate"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

const defaultLoginDeadline = 120 * time.Second

type DepStatusEntry struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type DaemonStatusResult struct {
	OK           bool             `json:"ok"`
	Error        string           `json:"error,omitempty"`
	Dependencies []DepStatusEntry `json:"dependencies,omitempty"`
}

type RefreshExpiredOptions struct {
	CfgDir         string
	HomeDir        string
	Backend        secret.SecureStorage
	Quiet          bool
	RunLogin       func(ctx context.Context, argv []string, tty *os.File) error
	DepReloadFn    func(ctx context.Context, name string, sec []byte) error
	DaemonStatusFn func(ctx context.Context) (*DaemonStatusResult, error)
	Instance       instance.Names
	Out            io.Writer
	Err            io.Writer
	LoginDeadline  time.Duration
	AcquireLockFn  func(ctx context.Context, lockPath string) (*hoststate.Lock, error)
}

func resolveRefreshExpiredInstance(opts RefreshExpiredOptions) instance.Names {
	if opts.Instance.Name == "" {
		return instance.Default()
	}
	return opts.Instance
}

func RefreshExpired(ctx context.Context, tty *os.File, opts RefreshExpiredOptions) error {
	cfg, err := loadSAGConfig(opts.CfgDir)
	if err != nil {
		return err
	}

	byProfile := map[string][]string{}
	for name, dep := range cfg.Dependencies {
		if dep.Kind != "aws-ssm" {
			continue
		}
		byProfile[dep.Profile] = append(byProfile[dep.Profile], name)
	}

	loginDeadline := opts.LoginDeadline
	if loginDeadline == 0 {
		loginDeadline = defaultLoginDeadline
	}

	acquireLock := opts.AcquireLockFn
	if acquireLock == nil {
		acquireLock = hoststate.AcquireLockWaitContext
	}

	lockPath := filepath.Join(opts.CfgDir, "lock")
	var lock *hoststate.Lock
	if opts.Quiet {
		lockCtx, lockCancel := context.WithTimeout(ctx, loginDeadline)
		defer lockCancel()
		lock, err = acquireLock(lockCtx, lockPath)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return fmt.Errorf("refuse lock: run sag credential refresh --expired on a terminal")
			}
			return fmt.Errorf("acquire refresh lock: %w", err)
		}
	} else {
		lock, err = hoststate.AcquireLockWait(lockPath)
		if err != nil {
			return fmt.Errorf("acquire refresh lock: %w", err)
		}
	}
	defer lock.Release()

	if opts.DaemonStatusFn != nil {
		status, statusErr := opts.DaemonStatusFn(ctx)
		if statusErr == nil && status != nil && status.OK {
			loginRequired := map[string]bool{}
			for _, dep := range status.Dependencies {
				if dep.State == "login_required" {
					loginRequired[dep.Name] = true
				}
			}
			anyWork := false
			for profile, depNames := range byProfile {
				needsWork := false
				for _, name := range depNames {
					if loginRequired[name] {
						needsWork = true
						break
					}
				}
				if !needsWork {
					continue
				}
				anyWork = true
				if err := refreshExpiredProfileDaemon(ctx, profile, depNames, tty, cfg, opts); err != nil {
					return err
				}
			}
			if !anyWork {
				return nil
			}
			return nil
		}
	}

	for profile, depNames := range byProfile {
		if err := refreshExpiredProfile(ctx, profile, depNames, tty, cfg, opts); err != nil {
			return err
		}
	}
	return nil
}

func writeSecretsAndReload(ctx context.Context, configPath string, depNames []string, cfg *config.Config, opts RefreshExpiredOptions, token awssso.SSOSecret) error {
	for _, name := range depNames {
		d, ok := cfg.Dependencies[name]
		if !ok {
			continue
		}
		ap, err := awssso.ParseAWSConfig(configPath, d.Profile)
		if err != nil {
			return err
		}
		ssoSec := awssso.BuildSecret(ap, token)
		data, err := json.Marshal(ssoSec)
		if err != nil {
			return fmt.Errorf("marshal sso secret: %w", err)
		}

		secName := resolveRefreshExpiredInstance(opts).DepSecret(name)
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

		if !opts.Quiet {
			fmt.Fprintf(opts.Out, "ok dependency %s secret %s\n", name, secName)
		}

		if opts.DepReloadFn != nil {
			if err := opts.DepReloadFn(ctx, name, data); err != nil {
				if errors.Is(err, depstatus.ErrLoginRequired) {
					return fmt.Errorf("dependency %s: %w", name, err)
				}
				fmt.Fprintf(opts.Err, "warn reload dep %s: %v\n", name, err)
			}
		}
	}
	return nil
}

func refreshExpiredProfile(ctx context.Context, profile string, depNames []string, tty *os.File, cfg *config.Config, opts RefreshExpiredOptions) error {
	configPath := filepath.Join(opts.HomeDir, ".aws", "config")

	dep, exists := cfg.Dependencies[depNames[0]]
	if !exists {
		return nil
	}

	awsProfile, err := awssso.ParseAWSConfig(configPath, dep.Profile)
	if err != nil {
		return err
	}

	cacheDir := filepath.Join(opts.HomeDir, ".aws", "sso", "cache")
	startUrl := awsProfile["sso_start_url"]
	ssoSession := awsProfile["sso_session"]

	token, found := awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
	if found && ssoTokenUsable(token, time.Now()) {
		return nil
	}

	if err := runExpiredLogin(ctx, profile, cfg, tty, opts); err != nil {
		return err
	}

	token, found = awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
	if !found {
		return fmt.Errorf("aws sso login: cached token not found after login for profile %s", profile)
	}

	return writeSecretsAndReload(ctx, configPath, depNames, cfg, opts, token)
}

func refreshExpiredProfileDaemon(ctx context.Context, profile string, depNames []string, tty *os.File, cfg *config.Config, opts RefreshExpiredOptions) error {
	configPath := filepath.Join(opts.HomeDir, ".aws", "config")

	dep, exists := cfg.Dependencies[depNames[0]]
	if !exists {
		return nil
	}

	awsProfile, err := awssso.ParseAWSConfig(configPath, dep.Profile)
	if err != nil {
		return err
	}

	cacheDir := filepath.Join(opts.HomeDir, ".aws", "sso", "cache")
	startUrl := awsProfile["sso_start_url"]
	ssoSession := awsProfile["sso_session"]

	token, found := awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
	if found && ssoTokenUsable(token, time.Now()) {
		err := writeSecretsAndReload(ctx, configPath, depNames, cfg, opts, token)
		if !errors.Is(err, depstatus.ErrLoginRequired) {
			return err
		}
	}

	if err := runExpiredLogin(ctx, profile, cfg, tty, opts); err != nil {
		return err
	}

	token, found = awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
	if !found {
		return fmt.Errorf("aws sso login: cached token not found after login for profile %s", profile)
	}

	return writeSecretsAndReload(ctx, configPath, depNames, cfg, opts, token)
}

func runExpiredLogin(ctx context.Context, profile string, cfg *config.Config, tty *os.File, opts RefreshExpiredOptions) error {
	loginKey := "aws/" + profile
	var argv []string
	if entry, ok := cfg.Logins[loginKey]; ok && len(entry.Command) > 0 {
		argv = entry.Command
	} else {
		argv = []string{"aws", "sso", "login", "--profile", profile}
	}

	loginDeadline := opts.LoginDeadline
	if loginDeadline == 0 {
		loginDeadline = defaultLoginDeadline
	}
	loginCtx, loginCancel := context.WithTimeout(ctx, loginDeadline)
	defer loginCancel()

	var runErr error
	if opts.RunLogin != nil {
		runErr = opts.RunLogin(loginCtx, argv, tty)
	} else {
		var loginStdout io.Writer = opts.Err
		if !opts.Quiet && tty != nil {
			loginStdout = opts.Out
		}
		runErr = execLogin(loginCtx, argv, loginStdout, opts.Err)
	}

	if runErr != nil {
		isCtxErr := errors.Is(runErr, context.DeadlineExceeded) || errors.Is(runErr, context.Canceled)
		if isCtxErr || tty == nil {
			code := -1
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) {
				code = exitErr.ExitCode()
			}
			return fmt.Errorf("refuse login aws/%s: command exited %d; run sag credential refresh --expired on a terminal", profile, code)
		}
		return fmt.Errorf("aws sso login: %w", runErr)
	}
	return nil
}

func execLogin(ctx context.Context, argv []string, stdout, stderr io.Writer) error {
	devNull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer devNull.Close()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = devNull
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}
