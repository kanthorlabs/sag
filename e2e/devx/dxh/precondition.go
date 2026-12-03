package dxh

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/kanthorlabs/sag/internal/instance"
)

const minFreeGiB = 10

type PreconditionConfig struct {
	CfgDir            string
	PortHeld          func() bool
	CfgExists         func() bool
	LaunchAgentExists func() bool
	QuadletExists     func() bool
	Marker            bool
	Names             instance.Names
}

func (cfg PreconditionConfig) names() instance.Names {
	if cfg.Names.Name == "" {
		return instance.Default()
	}
	return cfg.Names
}

func CheckPreconditions(ctx context.Context, r Runner, cfg PreconditionConfig) error {
	if err := checkMachine(ctx, r); err != nil {
		return err
	}
	if err := CheckFreeSpace(ctx, r); err != nil {
		return err
	}
	names := cfg.names()
	if err := checkContainers(ctx, r, names); err != nil {
		return err
	}
	if cfg.PortHeld != nil && cfg.PortHeld() {
		return fmt.Errorf("precondition: port %d is held", names.Port)
	}
	if names.IsDefault() {
		if err := checkVolumeAbsent(ctx, r); err != nil {
			return err
		}
		if err := checkImageAbsent(ctx, r); err != nil {
			return err
		}
		if err := checkSecrets(ctx, r); err != nil {
			return err
		}
	} else {
		if err := checkNamedVolumeAbsent(ctx, r, names.Volume()); err != nil {
			return err
		}
		if err := checkNamedSecretsAbsent(ctx, r, names); err != nil {
			return err
		}
	}
	if err := checkGroupSecretsAbsent(ctx, r); err != nil {
		return err
	}
	if cfg.CfgExists != nil && cfg.CfgExists() {
		return fmt.Errorf("precondition: cfg directory exists: %s", cfg.CfgDir)
	}
	if cfg.LaunchAgentExists != nil && cfg.LaunchAgentExists() {
		return fmt.Errorf("precondition: LaunchAgent plist exists")
	}
	return nil
}

func CheckFreeSpace(ctx context.Context, r Runner) error {
	out, err := r.Output(ctx, "podman", "machine", "ssh", "podman-machine-default", "df", "-Pk", "/var")
	if err != nil {
		return fmt.Errorf("precondition: df /var: %w", err)
	}
	gib, err := parseDFAvailable(string(out))
	if err != nil {
		return fmt.Errorf("precondition: df /var parse: %w", err)
	}
	if gib < minFreeGiB {
		return fmt.Errorf("precondition: fail podman machine free space %d GiB; need 10", gib)
	}
	return nil
}

func parseDFAvailable(output string) (int, error) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		if _, err := strconv.Atoi(fields[1]); err != nil {
			continue
		}
		avail, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			continue
		}
		return int(avail / (1024 * 1024)), nil
	}
	return 0, fmt.Errorf("no data row in df output")
}

func checkMachine(ctx context.Context, r Runner) error {
	out, err := r.Output(ctx, "podman", "machine", "list", "--format", "{{.Name}} {{.Running}}")
	if err != nil {
		return fmt.Errorf("precondition: podman machine list: %w", err)
	}
	lines := parseLines(out)
	if len(lines) != 1 {
		return fmt.Errorf("precondition: expected exactly one podman machine, got %d", len(lines))
	}
	parts := strings.Fields(lines[0])
	if len(parts) < 2 {
		return fmt.Errorf("precondition: unexpected machine list format: %q", lines[0])
	}
	if parts[1] != "true" {
		return fmt.Errorf("precondition: podman machine %s is not running", parts[0])
	}
	return nil
}

func checkContainers(ctx context.Context, r Runner, names instance.Names) error {
	for _, name := range []string{names.Container(), "sag-dev", "sag-dev-pg"} {
		out, err := r.Output(ctx, "podman", "ps", "-a", "--filter", "name=^"+name+"$", "--format", "{{.Names}}")
		if err != nil {
			return fmt.Errorf("precondition: podman ps %s: %w", name, err)
		}
		if strings.TrimSpace(string(out)) != "" {
			return fmt.Errorf("precondition: container %s exists", name)
		}
	}
	return nil
}

func checkVolumeAbsent(ctx context.Context, r Runner) error {
	_, err := r.Output(ctx, "podman", "volume", "inspect", "sag-state")
	if err == nil {
		return fmt.Errorf("precondition: volume sag-state exists")
	}
	return nil
}

func checkNamedVolumeAbsent(ctx context.Context, r Runner, volume string) error {
	_, err := r.Output(ctx, "podman", "volume", "inspect", volume)
	if err == nil {
		return fmt.Errorf("precondition: volume %s exists", volume)
	}
	return nil
}

func checkNamedSecretsAbsent(ctx context.Context, r Runner, names instance.Names) error {
	for _, name := range []string{names.MasterKeySecret(), names.TLSCertSecret(), names.TLSKeySecret(), names.AwsCredentialsSecret()} {
		out, err := r.Output(ctx, "podman", "secret", "ls", "--filter", "name=^"+name+"$", "--format", "{{.Name}}")
		if err != nil {
			return fmt.Errorf("precondition: secret ls %s: %w", name, err)
		}
		if strings.TrimSpace(string(out)) != "" {
			return fmt.Errorf("precondition: secret %s exists", name)
		}
	}
	allOut, err := r.Output(ctx, "podman", "secret", "ls", "--format", "{{.Name}}")
	if err != nil {
		return fmt.Errorf("precondition: secret ls sag.resource: %w", err)
	}
	for _, sname := range parseLines(allOut) {
		labelOut, err := r.Output(ctx, "podman", "secret", "inspect", sname, "--format", `{{index .Spec.Labels "sag.resource"}}`)
		if err != nil {
			return fmt.Errorf("precondition: secret inspect %s: %w", sname, err)
		}
		if strings.TrimSpace(string(labelOut)) == "" {
			continue
		}
		instOut, err := r.Output(ctx, "podman", "secret", "inspect", sname, "--format", `{{index .Spec.Labels "sag.instance"}}`)
		if err != nil {
			return fmt.Errorf("precondition: secret inspect %s: %w", sname, err)
		}
		if strings.TrimSpace(string(instOut)) == names.Name {
			return fmt.Errorf("precondition: secrets with sag.resource label exist for instance %s", names.Name)
		}
	}
	return nil
}

func checkImageAbsent(ctx context.Context, r Runner) error {
	out, err := r.Output(ctx, "podman", "image", "ls", "--filter", "reference=docker.io/kanthorlabs/sag", "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return fmt.Errorf("precondition: image ls: %w", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		return fmt.Errorf("precondition: image docker.io/kanthorlabs/sag exists")
	}
	return nil
}

func checkSecrets(ctx context.Context, r Runner) error {
	for _, name := range []string{"sag-master-key", "sag-tls-cert", "sag-tls-key", "sag-aws-credentials"} {
		out, err := r.Output(ctx, "podman", "secret", "ls", "--filter", "name=^"+name+"$", "--format", "{{.Name}}")
		if err != nil {
			return fmt.Errorf("precondition: secret ls %s: %w", name, err)
		}
		if strings.TrimSpace(string(out)) != "" {
			return fmt.Errorf("precondition: secret %s exists", name)
		}
	}
	allOut, err := r.Output(ctx, "podman", "secret", "ls", "--format", "{{.Name}}")
	if err != nil {
		return fmt.Errorf("precondition: secret ls sag.resource: %w", err)
	}
	for _, sname := range parseLines(allOut) {
		labelOut, err := r.Output(ctx, "podman", "secret", "inspect", sname, "--format", `{{index .Spec.Labels "sag.resource"}}`)
		if err != nil {
			return fmt.Errorf("precondition: secret inspect %s: %w", sname, err)
		}
		if strings.TrimSpace(string(labelOut)) != "" {
			return fmt.Errorf("precondition: secrets with sag.resource label exist")
		}
	}
	return nil
}

func checkGroupSecretsAbsent(ctx context.Context, r Runner) error {
	allOut, err := r.Output(ctx, "podman", "secret", "ls", "--format", "{{.Name}}")
	if err != nil {
		return fmt.Errorf("precondition: secret ls sag.group: %w", err)
	}
	for _, sname := range parseLines(allOut) {
		groupOut, err := r.Output(ctx, "podman", "secret", "inspect", sname, "--format", `{{index .Spec.Labels "sag.group"}}`)
		if err != nil {
			return fmt.Errorf("precondition: secret inspect %s: %w", sname, err)
		}
		if strings.TrimSpace(string(groupOut)) != "" {
			return fmt.Errorf("precondition: secrets with sag.group label exist")
		}
	}
	return nil
}

func CheckPreconditionsWithRecovery(ctx context.Context, r Runner, cfg PreconditionConfig, teardown func(context.Context) error) error {
	err := CheckPreconditions(ctx, r, cfg)
	if err == nil {
		return nil
	}
	if !cfg.Marker {
		return err
	}
	if err2 := teardown(ctx); err2 != nil {
		return fmt.Errorf("precondition: recovery teardown: %w", err2)
	}
	return CheckPreconditions(ctx, r, cfg)
}

func CheckLinuxPreconditions(ctx context.Context, r Runner, cfg PreconditionConfig) error {
	if err := CheckLinuxFreeSpace(ctx, r); err != nil {
		return err
	}
	names := cfg.names()
	if err := checkContainers(ctx, r, names); err != nil {
		return err
	}
	if cfg.PortHeld != nil && cfg.PortHeld() {
		return fmt.Errorf("precondition: port %d is held", names.Port)
	}
	if names.IsDefault() {
		if err := checkVolumeAbsent(ctx, r); err != nil {
			return err
		}
		if err := checkImageAbsent(ctx, r); err != nil {
			return err
		}
		if err := checkSecrets(ctx, r); err != nil {
			return err
		}
	} else {
		if err := checkNamedVolumeAbsent(ctx, r, names.Volume()); err != nil {
			return err
		}
		if err := checkNamedSecretsAbsent(ctx, r, names); err != nil {
			return err
		}
	}
	if err := checkGroupSecretsAbsent(ctx, r); err != nil {
		return err
	}
	if cfg.CfgExists != nil && cfg.CfgExists() {
		return fmt.Errorf("precondition: cfg directory exists: %s", cfg.CfgDir)
	}
	if cfg.QuadletExists == nil {
		return fmt.Errorf("precondition: QuadletExists is not set")
	}
	if cfg.QuadletExists() {
		return fmt.Errorf("precondition: quadlet file exists")
	}
	return checkLinuxUnit(ctx, r, names)
}

func CheckLinuxFreeSpace(ctx context.Context, r Runner) error {
	out, err := r.Output(ctx, "podman", "info", "--format", "{{.Store.GraphRoot}}")
	if err != nil {
		return fmt.Errorf("precondition: podman info: %w", err)
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return fmt.Errorf("precondition: empty podman graph root")
	}
	dfOut, err := r.Output(ctx, "df", "-Pk", root)
	if err != nil {
		return fmt.Errorf("precondition: df %s: %w", root, err)
	}
	gib, err := parseDFAvailable(string(dfOut))
	if err != nil {
		return fmt.Errorf("precondition: df %s parse: %w", root, err)
	}
	if gib < minFreeGiB {
		return fmt.Errorf("precondition: fail podman store free space %d GiB; need 10", gib)
	}
	return nil
}

func CheckLinuxPreconditionsWithRecovery(ctx context.Context, r Runner, cfg PreconditionConfig, teardown func(context.Context) error) error {
	err := CheckLinuxPreconditions(ctx, r, cfg)
	if err == nil {
		return nil
	}
	if !cfg.Marker {
		return err
	}
	if err2 := teardown(ctx); err2 != nil {
		return fmt.Errorf("precondition: recovery teardown: %w", err2)
	}
	return CheckLinuxPreconditions(ctx, r, cfg)
}

func checkLinuxUnit(ctx context.Context, r Runner, names instance.Names) error {
	unit := names.SystemdUnit() + ".service"
	out, err := r.Output(ctx, "systemctl", "--user", "show", "-p", "LoadState", "--value", unit)
	if err != nil {
		return fmt.Errorf("precondition: systemctl --user show %s: %w", unit, err)
	}
	if state := strings.TrimSpace(string(out)); state != "not-found" {
		return fmt.Errorf("precondition: unit %s exists (LoadState %s)", unit, state)
	}
	return nil
}
