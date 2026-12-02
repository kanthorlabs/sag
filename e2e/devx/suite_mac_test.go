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

var macTests = map[string]func(*testing.T, context.Context){}

func TestDevxMac(t *testing.T) {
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

	groups := []struct {
		name  string
		tests []string
	}{
		{"macboot", []string{"DXAC34_MacBootstrap"}},
		{"maccred", []string{"DXAC35_MacCredential"}},
		{"macpkg", []string{"DXAC38_MacPkgChecksum"}},
		{"mactailscale", []string{"DXAC52_MacTailscale"}},
	}
	for _, g := range groups {
		dxh.RunGroup(t, ctx, r, tcfg, g.name, tagImage, func(t *testing.T) {
			for _, name := range g.tests {
				fn := macTests[name]
				t.Run(name, func(t *testing.T) {
					if fn == nil {
						t.Fatal("not implemented")
					}
					fn(t, ctx)
				})
			}
		})
	}
}
