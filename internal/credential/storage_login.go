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
	"strings"
	"time"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

var ErrStorageNoTerminal = errors.New("refuse storage login needs a terminal; run sag storage login on a terminal")

type StorageLoginOptions struct {
	CfgDir       string
	HomeDir      string
	Backend      secret.SecureStorage
	RunSSOLogin  func(ctx context.Context, profile string, tty *os.File) error
	ServiceStart func(ctx context.Context, out io.Writer) error
	ContainerRun func(ctx context.Context) (bool, error)
	StorageCheck func(ctx context.Context, out io.Writer) error
	Out          io.Writer
	Err          io.Writer
}

func StorageLoginProfile(ctx context.Context, tty *os.File, opts StorageLoginOptions) error {
	cfg, err := loadSAGConfig(opts.CfgDir)
	if err != nil {
		return err
	}

	if cfg.Storage.AWS.Profile == "" {
		return fmt.Errorf("storage login: storage.aws.profile is not set in sag.yaml")
	}

	configPath := filepath.Join(opts.HomeDir, ".aws", "config")
	profile, err := awssso.ParseAWSConfig(configPath, cfg.Storage.AWS.Profile)
	if err != nil {
		return err
	}

	cacheDir := filepath.Join(opts.HomeDir, ".aws", "sso", "cache")
	startUrl := profile["sso_start_url"]
	ssoSession := profile["sso_session"]

	token, found := awssso.FindCachedToken(cacheDir, startUrl, ssoSession)
	if !found || !ssoTokenUsable(token, time.Now()) {
		if tty == nil {
			return ErrStorageNoTerminal
		}
		if err := opts.RunSSOLogin(ctx, cfg.Storage.AWS.Profile, tty); err != nil {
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

	secretName := cfg.Instance.StorageSSOSecret()
	cred := secret.NewCredential(secretName, data)
	if err := writeStorageSecret(ctx, opts.Backend, secretName, cred, cfg.Instance); err != nil {
		return err
	}

	fmt.Fprintf(opts.Out, "ok storage secret %s\n", secretName)
	return startStorageService(ctx, opts)
}

type StorageStaticLoginOptions struct {
	CfgDir       string
	Backend      secret.SecureStorage
	ReadKey      func(label string) (string, error)
	ServiceStart func(ctx context.Context, out io.Writer) error
	ContainerRun func(ctx context.Context) (bool, error)
	StorageCheck func(ctx context.Context, out io.Writer) error
	Out          io.Writer
	Err          io.Writer
}

func StorageLoginStatic(ctx context.Context, opts StorageStaticLoginOptions) error {
	cfg, err := loadSAGConfig(opts.CfgDir)
	if err != nil {
		return err
	}

	if cfg.Storage.AWS.Credentials == "" {
		return fmt.Errorf("storage login --static: storage.aws.credentials is not set in sag.yaml")
	}

	name := string(cfg.Storage.AWS.Credentials)

	accessKeyID, err := opts.ReadKey("AWS Access Key ID")
	if err != nil {
		return err
	}
	accessKeyID = strings.TrimSpace(accessKeyID)

	secretAccessKey, err := opts.ReadKey("AWS Secret Access Key")
	if err != nil {
		return err
	}
	secretAccessKey = strings.TrimSpace(secretAccessKey)

	content := "[default]\naws_access_key_id = " + accessKeyID + "\naws_secret_access_key = " + secretAccessKey + "\n"
	cred := secret.NewCredential(name, []byte(content))
	if err := writeStorageSecret(ctx, opts.Backend, name, cred, cfg.Instance); err != nil {
		return err
	}

	fmt.Fprintf(opts.Out, "ok storage secret %s\n", name)
	return startStorageServiceWith(ctx, opts.ServiceStart, opts.ContainerRun, opts.StorageCheck, opts.Out)
}

func writeStorageSecret(ctx context.Context, backend secret.SecureStorage, name string, cred secret.Credential, inst instance.Names) error {
	labels := map[string]string{"sag.kind": "storage", "sag.instance": inst.Name}
	err := backend.Put(ctx, name, cred, labels)
	if err == nil {
		return nil
	}
	if err != secret.ErrExists {
		return fmt.Errorf("write secret %s: %w", name, err)
	}
	if err := backend.Delete(ctx, name); err != nil {
		return fmt.Errorf("replace secret %s: delete: %w", name, err)
	}
	if err := backend.Put(ctx, name, cred, labels); err != nil {
		return fmt.Errorf("replace secret %s: put: %w", name, err)
	}
	return nil
}

func startStorageService(ctx context.Context, opts StorageLoginOptions) error {
	return startStorageServiceWith(ctx, opts.ServiceStart, opts.ContainerRun, opts.StorageCheck, opts.Out)
}

func startStorageServiceWith(ctx context.Context, serviceStart func(ctx context.Context, out io.Writer) error, containerRun func(ctx context.Context) (bool, error), storageCheck func(ctx context.Context, out io.Writer) error, out io.Writer) error {
	if serviceStart == nil || containerRun == nil {
		return nil
	}
	running, err := containerRun(ctx)
	if err != nil {
		return err
	}
	if !running {
		return nil
	}
	if err := serviceStart(ctx, out); err != nil {
		return err
	}
	if storageCheck == nil {
		return nil
	}
	return storageCheck(ctx, out)
}

func RunSSOLogin(ctx context.Context, profile string, tty *os.File) error {
	devNull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer devNull.Close()
	cmd := exec.CommandContext(ctx, "aws", "sso", "login", "--profile", profile)
	cmd.Stdin = devNull
	cmd.Stdout = tty
	cmd.Stderr = tty
	return cmd.Run()
}
