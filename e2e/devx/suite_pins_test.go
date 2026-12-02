//go:build devxe2e

package devx_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
	"github.com/kanthorlabs/sag/internal/instance"
)

func TestDevxPins(t *testing.T) {
	freePort, err := dxh.FindFreePort()
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	sagCfgDir := t.TempDir()
	suiteInst := instance.Names{Name: dxh.SuiteInstanceName, Port: freePort}
	if err := dxh.WriteSuiteConfig(sagCfgDir, suiteInst); err != nil {
		t.Fatalf("write suite config: %v", err)
	}
	t.Setenv("SAG_CONFIG_DIR", sagCfgDir)
	dxh.SetSuiteNames(suiteInst)
	defer dxh.SetSuiteNames(instance.Default())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	r := dxh.NewRunner()
	home := os.Getenv("HOME")
	tcfg := dxh.TeardownConfig{
		Home:   home,
		UID:    fmt.Sprintf("%d", os.Getuid()),
		CfgDir: sagCfgDir,
		Names:  suiteInst,
	}
	pcfg := dxh.PreconditionConfig{
		CfgDir:   sagCfgDir,
		PortHeld: func() bool { return isPortHeld(fmt.Sprintf("127.0.0.1:%d", freePort)) },
		CfgExists: func() bool {
			_, err := os.Stat(filepath.Join(sagCfgDir, "ca.pem"))
			return err == nil
		},
		LaunchAgentExists: func() bool {
			return pathExists(filepath.Join(home, "Library", "LaunchAgents", suiteInst.LaunchAgent()+".plist"))
		},
		QuadletExists: func() bool {
			return pathExists(filepath.Join(home, ".config", "containers", "systemd", suiteInst.Quadlet()))
		},
		Names: suiteInst,
	}
	devDir, err := dxh.SharedDevDir()
	if err != nil {
		t.Fatal(err)
	}
	markerFile := filepath.Join(devDir, "local", "devx-run-active")

	cleanup := dxh.SuiteEntry(t, r, pcfg, tcfg, markerFile)
	defer cleanup()

	tagImage := func() error { return dxh.GroupSetupImage(ctx, r) }

	dxh.RunGroup(t, ctx, r, tcfg, "pins", tagImage, func(t *testing.T) {
		t.Run("DXAC06_InstallApproval", func(t *testing.T) { DXAC06_InstallApproval(t, ctx) })
		t.Run("DXAC07_ReleaseChecksum", func(t *testing.T) { DXAC07_ReleaseChecksum(t, ctx) })
	})

	dxh.RunGroup(t, ctx, r, tcfg, "version-rule", tagImage, func(t *testing.T) {
		t.Run("DXAC08_VersionRule", func(t *testing.T) { DXAC08_VersionRule(t, ctx) })
	})
}
