package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/stepline"
)

var runListDeps = credential.ListDeps

var fetchDepStatesFn func(ctx context.Context, runner podman.Runner, stderr io.Writer, names instance.Names) map[string]string = fetchDepStates

func fetchDepStates(ctx context.Context, runner podman.Runner, stderr io.Writer, names instance.Names) map[string]string {
	statusCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := runner.Run(statusCtx, nil, "container", "inspect", "--format", "{{.State.Running}}", names.Container())
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		stepline.New(stderr).Line(stepline.StatusWarn, "dep-status", "unreachable; dependency state unknown")
		return nil
	}
	out, err = runner.Exec(statusCtx, nil, names.Container(), "sag", "dep", "status", "--json")
	if err != nil {
		stepline.New(stderr).Line(stepline.StatusWarn, "dep-status", "unreachable; dependency state unknown")
		return nil
	}
	var result credential.DaemonStatusResult
	if err := json.Unmarshal(bytes.TrimSpace(out), &result); err != nil {
		stepline.New(stderr).Line(stepline.StatusWarn, "dep-status", "unreachable; dependency state unknown")
		return nil
	}
	states := make(map[string]string, len(result.Dependencies))
	for _, d := range result.Dependencies {
		states[d.Name] = d.State
	}
	return states
}

func lookupDepEntry(ctx context.Context, name, cfgDir string, backend secret.SecureStorage, runner podman.Runner, stderr io.Writer, names instance.Names) (credential.DepEntry, error) {
	depOpts := credential.ListDepsOptions{
		SAGYaml:  filepath.Join(cfgDir, "sag.yaml"),
		Backend:  backend,
		Instance: names,
	}
	deps, err := runListDeps(ctx, depOpts)
	if err != nil {
		return credential.DepEntry{}, err
	}
	for _, d := range deps {
		if d.Name == name {
			states := fetchDepStatesFn(ctx, runner, stderr, names)
			if s, ok := states[name]; ok {
				d.State = s
			}
			return d, nil
		}
	}
	return credential.DepEntry{}, errors.New("not found")
}

func makeDepReloadFn(r podman.Runner, names instance.Names) func(ctx context.Context, name string, sec []byte) error {
	return func(ctx context.Context, name string, sec []byte) error {
		_, err := r.Exec(ctx, bytes.NewReader(sec), names.Container(), "sag", "dep", "reload", name)
		if err != nil {
			var re *podman.RunError
			if errors.As(err, &re) && (re.ExitCode == 125 || strings.Contains(re.Stderr, "no such container") || strings.Contains(re.Stderr, "container not found")) {
				return nil
			}
			if errors.As(err, &re) && strings.Contains(re.Stderr, "reload failed: "+depstatus.ErrLoginRequired.Error()) {
				return depstatus.ErrLoginRequired
			}
			return err
		}
		return nil
	}
}

func makeDaemonStatusFn(r podman.Runner, names instance.Names) func(ctx context.Context) (*credential.DaemonStatusResult, error) {
	return func(ctx context.Context) (*credential.DaemonStatusResult, error) {
		statusCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := r.Run(statusCtx, nil, "container", "inspect", "--format", "{{.State.Running}}", names.Container())
		if err != nil || strings.TrimSpace(string(out)) != "true" {
			return nil, fmt.Errorf("container %s not running", names.Container())
		}
		out, err = r.Exec(statusCtx, nil, names.Container(), "sag", "dep", "status", "--json")
		if err != nil {
			return nil, fmt.Errorf("dep status: %w", err)
		}
		var result credential.DaemonStatusResult
		if err := json.Unmarshal(bytes.TrimSpace(out), &result); err != nil {
			return nil, fmt.Errorf("parse dep status: %w", err)
		}
		return &result, nil
	}
}
