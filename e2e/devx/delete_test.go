//go:build devxe2e

package devx_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	deleteTests["DXAC20_Delete"] = func(t *testing.T, ctx context.Context) {
		DXAC20_Delete(t, ctx)
	}
}

func DXAC20_Delete(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC20: wait launch agent idle: %v", err)
	}

	out, err := r.Output(ctx, "podman", "container", "inspect", dxh.SuiteNames().Container())
	if err != nil {
		t.Fatalf("DXAC20: container inspect before delete: %v", err)
	}
	var before []inspectResult
	if err := json.Unmarshal(out, &before); err != nil || len(before) != 1 {
		t.Fatalf("DXAC20: container inspect parse before delete: %v", err)
	}
	foundBefore := false
	for _, s := range before[0].Config.Secrets {
		if s.Name == dxh.SuiteNames().ResConnSecret("canary") {
			foundBefore = true
			break
		}
	}
	if !foundBefore {
		t.Fatal("DXAC20: " + dxh.SuiteNames().ResConnSecret("canary") + " not in container inspect before delete; positive control failed")
	}

	code, tty := deleteViaStartTTY(t, ctx, "canary")
	if code != 0 {
		t.Fatalf("DXAC20: delete canary: exit %d; want 0; output: %s", code, tty.RawOutput())
	}

	if secretExists(ctx, t, dxh.SuiteNames().ResConnSecret("canary")) {
		t.Fatalf("DXAC20: canary conn secret still exists after delete")
	}

	home := os.Getenv("HOME")
	sagYAML := filepath.Join(dxh.CfgDir(home), "sag.yaml")
	data, err := os.ReadFile(sagYAML)
	if err != nil {
		t.Fatalf("DXAC20: read sag.yaml: %v", err)
	}
	if strings.Contains(string(data), "canary:") {
		t.Fatalf("DXAC20: canary still in sag.yaml")
	}

	if _, err := r.Output(ctx, "podman", "cp", dxh.SuiteNames().Container()+":/var/lib/sag/approvals/canary.revoked.json", "-"); err != nil {
		t.Fatalf("DXAC20: tombstone missing: %v", err)
	}

	out, err = r.Output(ctx, "podman", "secret", "ls", "--filter", "name="+dxh.SuiteNames().Name+"-res-canary", "--format", "{{.Name}}")
	if err != nil {
		t.Fatalf("DXAC20: secret ls: %v", err)
	}
	if strings.Contains(string(out), dxh.SuiteNames().Name+"-res-canary") {
		t.Fatalf("DXAC20: canary secret still exists: %s", out)
	}

	out, err = r.Output(ctx, "podman", "container", "inspect", dxh.SuiteNames().Container())
	if err != nil {
		t.Fatalf("DXAC20: container inspect after delete: %v", err)
	}
	var after []inspectResult
	if err := json.Unmarshal(out, &after); err != nil || len(after) != 1 {
		t.Fatalf("DXAC20: container inspect parse after delete: %v", err)
	}
	for _, s := range after[0].Config.Secrets {
		if s.Name == dxh.SuiteNames().ResConnSecret("canary") {
			t.Fatal("DXAC20: " + dxh.SuiteNames().ResConnSecret("canary") + " still in container inspect after delete")
		}
	}
}
