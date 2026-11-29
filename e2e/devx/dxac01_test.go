//go:build devxe2e

package devx_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func DXAC01_Bootstrap(t *testing.T, ctx context.Context) {
	t.Helper()

	out, err := runSAGOutput(t, ctx, "bootstrap",
		"--autostart", "yes",
		"--agent-setup", "claude-code=no",
		"--agent-setup", "pi=no")
	if err != nil {
		t.Fatalf("bootstrap --autostart yes: %v\n%s", err, out)
	}

	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)

	caPath := filepath.Join(cfgDir, "ca.pem")
	if err := healthzOK(ctx, caPath); err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}

	r := dxh.NewRunner()
	uid := fmt.Sprintf("%d", os.Getuid())
	if runtime.GOOS == "linux" {
		depOut, depErr := r.Output(ctx, "systemctl", "--user", "list-dependencies", "default.target")
		if depErr != nil {
			t.Fatalf("systemctl --user list-dependencies default.target: %v\n%s", depErr, depOut)
		}
		if !strings.Contains(string(depOut), "sag.service") {
			t.Fatalf("sag.service not in default.target dependencies:\n%s", depOut)
		}
	} else {
		lOut, lErr := r.Output(ctx, "launchctl", "print", "gui/"+uid+"/net.kanthorlabs.sag")
		if lErr != nil {
			t.Fatalf("launchctl print gui/%s/net.kanthorlabs.sag: %v\n%s", uid, lErr, lOut)
		}
	}
}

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

func healthzFails(ctx context.Context, caPath string) bool {
	err := healthzOK(ctx, caPath)
	return err != nil
}

func containerRunning(ctx context.Context) bool {
	r := dxh.NewRunner()
	out, err := r.Output(ctx, "podman", "container", "inspect", "sag", "--format", "{{.State.Running}}")
	return err == nil && strings.TrimSpace(string(out)) == "true"
}
