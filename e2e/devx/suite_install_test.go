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

var installTests = map[string]func(*testing.T, context.Context){}

func TestDevxInstall(t *testing.T) {
	freePort, err := dxh.FindFreePort()
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	sagCfgDir := filepath.Join(t.TempDir(), "sag")
	suiteInst := instance.Names{Name: dxh.SuiteInstanceName, Port: freePort, Image: dxh.TestImage}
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

	installOrder := []string{
		"DXAC05_PodmanAptInstall",
	}
	dxh.RunGroup(t, ctx, r, tcfg, "install", nil, func(t *testing.T) {
		for _, name := range installOrder {
			name := name
			fn := installTests[name]
			t.Run(name, func(t *testing.T) {
				if fn == nil {
					t.Fatal("not implemented")
				}
				fn(t, ctx)
			})
		}
	})
}
