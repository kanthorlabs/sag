//go:build devxe2e

package devx_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func launchAgentShows(ctx context.Context, uid string) bool {
	r := dxh.NewRunner()
	_, err := r.Output(ctx, "launchctl", "print", "gui/"+uid+"/"+dxh.SuiteNames().LaunchAgent())
	return err == nil
}

func systemdUnitInDefaultTarget(ctx context.Context) bool {
	r := dxh.NewRunner()
	out, err := r.Output(ctx, "systemctl", "--user", "list-dependencies", "default.target")
	return err == nil && strings.Contains(string(out), dxh.SuiteNames().SystemdUnit()+".service")
}

func plistExists(home string) bool {
	p := filepath.Join(home, "Library", "LaunchAgents", dxh.SuiteNames().LaunchAgent()+".plist")
	_, err := os.Stat(p)
	return err == nil
}

func plistContent(home string) (string, error) {
	p := filepath.Join(home, "Library", "LaunchAgents", dxh.SuiteNames().LaunchAgent()+".plist")
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func quadletPath(home string) string {
	return filepath.Join(home, ".config", "containers", "systemd", dxh.SuiteNames().Quadlet())
}

func quadletExists(home string) bool {
	_, err := os.Stat(quadletPath(home))
	return err == nil
}

func quadletContent(home string) (string, error) {
	b, err := os.ReadFile(quadletPath(home))
	if err != nil {
		return "", err
	}
	return string(b), nil
}
