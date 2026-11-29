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
	_, err := r.Output(ctx, "launchctl", "print", "gui/"+uid+"/net.kanthorlabs.sag")
	return err == nil
}

func systemdUnitInDefaultTarget(ctx context.Context) bool {
	r := dxh.NewRunner()
	out, err := r.Output(ctx, "systemctl", "--user", "list-dependencies", "default.target")
	return err == nil && strings.Contains(string(out), "sag.service")
}

func plistExists(home string) bool {
	p := filepath.Join(home, "Library", "LaunchAgents", "net.kanthorlabs.sag.plist")
	_, err := os.Stat(p)
	return err == nil
}

func plistContent(home string) (string, error) {
	p := filepath.Join(home, "Library", "LaunchAgents", "net.kanthorlabs.sag.plist")
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func quadletPath(home string) string {
	return filepath.Join(home, ".config", "containers", "systemd", "sag.container")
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
