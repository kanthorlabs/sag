package cli

import (
	"os"
	"path/filepath"
	"strconv"

	sagimage "github.com/kanthorlabs/sag/internal/image"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/hoststate"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/secret"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
	"github.com/kanthorlabs/sag/internal/service"
)

const backendFlagPodman = "podman"

var (
	buildCfgNoLockFn = defaultBuildCfgNoLock
	userHomeDir      = os.UserHomeDir
)

func defaultBuildCfgNoLock() (service.Config, func(), error) {
	p, err := hoststate.ResolvePaths()
	if err != nil {
		return service.Config{}, noop, err
	}
	answers, err := hoststate.LoadAnswers(p)
	if err != nil {
		return service.Config{}, noop, err
	}
	podmanPath, err := hoststate.FindPodman(answers.PodmanPath)
	if err != nil {
		return service.Config{}, noop, err
	}
	home, err := userHomeDir()
	if err != nil {
		return service.Config{}, noop, err
	}
	binPath, err := os.Executable()
	if err != nil {
		return service.Config{}, noop, err
	}
	imageRef, _ := sagimage.Reference()
	inst, err := loadInstanceNames(p.Cfg)
	if err != nil {
		return service.Config{}, noop, err
	}
	return service.Config{
		Podman:   podman.Runner{Path: podmanPath},
		CfgDir:   p.Cfg,
		UID:      strconv.Itoa(os.Getuid()),
		Home:     home,
		BinPath:  binPath,
		Image:    imageRef,
		Instance: inst,
	}, noop, nil
}

func loadSAGConfig(cfgDir string) (*config.Config, error) {
	path := filepath.Join(cfgDir, "sag.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &config.Config{Resources: map[string]config.Resource{}}, nil
		}
		return nil, err
	}
	return cfg, nil
}

func loadAWSBackend(cfgDir string) (secret.SecureStorage, error) {
	sagCfg, err := loadSAGConfig(cfgDir)
	if err != nil {
		return nil, err
	}
	if sagCfg.Storage.AWS.Region == "" {
		return nil, nil
	}
	return credential.BackendFor(sagCfg, secret.BackendAWSSM)
}

var resolveHostConfigPathFn = func() (string, error) {
	p, err := hoststate.ResolvePaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(p.Cfg, "sag.yaml"), nil
}

func newPodmanBackend(runner podman.Runner) secret.SecureStorage {
	return secretpodman.New(runner)
}
