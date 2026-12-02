package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/hoststate"
	"github.com/kanthorlabs/sag/internal/image"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
	"github.com/kanthorlabs/sag/internal/stepline"
)

var (
	buildCfgFn    = defaultBuildCfg
	startFn       = service.Start
	stopFn        = service.Stop
	serviceGOOS   = runtime.GOOS
	serviceGOARCH = runtime.GOARCH
)

const serviceStartUsage = "usage: sag service start"

func serviceStartRun(_ *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, serviceStartUsage)
		return ExitUsage
	}
	if err := service.CheckPlatform(serviceGOOS, serviceGOARCH); err != nil {
		return fail(std, err)
	}
	cfg, release, err := buildCfgFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()
	out := stepline.New(std.Out)
	if err := startFn(context.Background(), cfg, out); err != nil {
		return fail(std, err)
	}
	return ExitOK
}

const serviceStopUsage = "usage: sag service stop"

func serviceStopRun(_ *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, serviceStopUsage)
		return ExitUsage
	}
	if err := service.CheckPlatform(serviceGOOS, serviceGOARCH); err != nil {
		return fail(std, err)
	}
	cfg, release, err := buildCfgFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()
	out := stepline.New(std.Out)
	if err := stopFn(context.Background(), cfg, out); err != nil {
		return fail(std, err)
	}
	return ExitOK
}

func defaultBuildCfg() (service.Config, func(), error) {
	p, err := hoststate.ResolvePaths()
	if err != nil {
		return service.Config{}, noop, err
	}
	lock, err := hoststate.AcquireLock(p)
	if err != nil {
		return service.Config{}, noop, err
	}
	release := func() { _ = lock.Release() }

	answers, err := hoststate.LoadAnswers(p)
	if err != nil {
		release()
		return service.Config{}, noop, err
	}

	podmanPath, err := hoststate.FindPodman(answers.PodmanPath)
	if err != nil {
		release()
		return service.Config{}, noop, err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		release()
		return service.Config{}, noop, err
	}

	binPath, err := os.Executable()
	if err != nil {
		release()
		return service.Config{}, noop, err
	}

	imageRef, _ := image.Reference()
	inst, err := loadInstanceNames(p.Cfg)
	if err != nil {
		release()
		return service.Config{}, noop, err
	}
	cfg := service.Config{
		Podman:   podman.Runner{Path: podmanPath},
		CfgDir:   p.Cfg,
		UID:      strconv.Itoa(os.Getuid()),
		Home:     home,
		BinPath:  binPath,
		Image:    imageRef,
		Instance: inst,
	}
	return cfg, release, nil
}

func loadInstanceNames(cfgDir string) (instance.Names, error) {
	path := filepath.Join(cfgDir, "sag.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return instance.Default(), nil
		}
		return instance.Names{}, err
	}
	return cfg.Instance, nil
}

func noop() {}
