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
		if !strings.Contains(string(depOut), dxh.SuiteNames().SystemdUnit()+".service") {
			t.Fatalf("%s not in default.target dependencies:\n%s", dxh.SuiteNames().SystemdUnit()+".service", depOut)
		}
	} else {
		lOut, lErr := r.Output(ctx, "launchctl", "print", "gui/"+uid+"/"+dxh.SuiteNames().LaunchAgent())
		if lErr != nil {
			t.Fatalf("launchctl print gui/%s/%s: %v\n%s", uid, dxh.SuiteNames().LaunchAgent(), lErr, lOut)
		}
	}
}

func healthzFails(ctx context.Context, caPath string) bool {
	err := healthzOK(ctx, caPath)
	return err != nil
}
