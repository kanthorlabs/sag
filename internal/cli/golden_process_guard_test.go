package cli

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/kanthorlabs/sag/internal/bootstrap"
	"github.com/kanthorlabs/sag/internal/service"
	"github.com/kanthorlabs/sag/internal/stepline"
)

var errGoldenProcess = errors.New("golden case reached a host process")

func blockHostProcesses(t *testing.T) {
	t.Helper()
	reached := func(seam string) {
		t.Errorf("golden case reached %s; a golden case must stop before any host process", seam)
	}
	oldStream, oldTTY, oldForward := runPodmanStream, execHostTTY, execHostForward
	oldBootstrap, oldStart, oldStop := runBootstrap, startFn, stopFn
	oldBuildCfg, oldBuildCfgNoLock := buildCfgFn, buildCfgNoLockFn
	runPodmanStream = func(context.Context, io.Writer, io.Writer, string, []string) error {
		reached("podman stream")
		return errGoldenProcess
	}
	execHostTTY = func(context.Context, string, []string) error {
		reached("podman exec tty")
		return errGoldenProcess
	}
	execHostForward = func(context.Context, string, IO, []string) int {
		reached("podman exec forward")
		return ExitFailure
	}
	runBootstrap = func(context.Context, bootstrap.Flags, IO) error {
		reached("bootstrap")
		return errGoldenProcess
	}
	startFn = func(context.Context, service.Config, stepline.Writer) error {
		reached("service start")
		return errGoldenProcess
	}
	stopFn = func(context.Context, service.Config, stepline.Writer) error {
		reached("service stop")
		return errGoldenProcess
	}
	buildCfgFn = func() (service.Config, func(), error) {
		reached("host config load")
		return service.Config{}, func() {}, errGoldenProcess
	}
	buildCfgNoLockFn = func() (service.Config, func(), error) {
		reached("host config load")
		return service.Config{}, func() {}, errGoldenProcess
	}
	t.Cleanup(func() {
		runPodmanStream, execHostTTY, execHostForward = oldStream, oldTTY, oldForward
		runBootstrap, startFn, stopFn = oldBootstrap, oldStart, oldStop
		buildCfgFn, buildCfgNoLockFn = oldBuildCfg, oldBuildCfgNoLock
	})
}
