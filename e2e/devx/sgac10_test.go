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
	groupTests["SGAC10_DeleteGroupedCredential"] = func(t *testing.T, ctx context.Context) {
		SGAC10_DeleteGroupedCredential(t, ctx)
	}
}

func SGAC10_DeleteGroupedCredential(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)

	r := dxh.NewRunner()
	uid := fmt.Sprintf("%d", os.Getuid())
	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)
	sagYAMLPath := filepath.Join(cfgDir, "sag.yaml")

	const item = "sag-test-sg-personal"
	const group = "personal"

	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, name := range []string{"sgac08-orders", "sgac08-users"} {
			deleteViaStartTTY(t, cleanCtx, name)
		}
		r.Output(cleanCtx, "podman", "secret", "rm", item)
		removeGroupFromSAGYAML(t, sagYAMLPath, group)
	})

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC10: wait idle: %v", err)
	}

	code, tty := deleteViaStartTTY(t, ctx, "sgac08-orders")
	if code != 0 {
		t.Fatalf("SGAC10: delete orders exit %d; output: %s", code, tty.RawOutput())
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC10: wait idle after delete orders: %v", err)
	}

	content := readGroupItem(ctx, t, r, item)
	if _, ok := content["sgac08-orders.conn"]; ok {
		t.Error("SGAC10: sgac08-orders.conn still in group item after delete")
	}
	if _, ok := content["sgac08-users.conn"]; !ok {
		t.Error("SGAC10: sgac08-users.conn removed from group item")
	}

	code, tty = deleteViaStartTTY(t, ctx, "sgac08-users")
	if code != 0 {
		t.Fatalf("SGAC10: delete users exit %d; output: %s", code, tty.RawOutput())
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC10: wait idle after delete users: %v", err)
	}

	rawOut, err := r.Output(ctx, "podman", "secret", "inspect", "--showsecret", item, "--format", "{{.SecretData}}")
	if err != nil {
		t.Fatalf("SGAC10: item still exists check: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(rawOut))), &m); err != nil {
		t.Fatalf("SGAC10: parse item JSON: %v", err)
	}
	if len(m) != 0 {
		t.Errorf("SGAC10: item not empty after delete users; key count: %d", len(m))
	}

	code2, tty2 := deleteViaStartTTY(t, ctx, "sgac08-users")
	if code2 == 0 {
		t.Fatal("SGAC10: second delete users: want non-zero exit, got 0")
	}
	if !strings.Contains(tty2.RawOutput(), "not found") {
		t.Errorf("SGAC10: second delete users output %q; want 'not found'", tty2.RawOutput())
	}
}
