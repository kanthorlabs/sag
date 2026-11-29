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
			if resourceInSAGYAML(t, sagYAMLPath, name) {
				deleteViaStartTTY(t, cleanCtx, name)
			}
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

	code2, out2 := runCredentialDeleteToExit(t, ctx, "sgac08-users")
	if code2 != 1 {
		t.Fatalf("SGAC10: second delete users: exit %d, want 1", code2)
	}
	if !strings.Contains(out2, "resource sgac08-users not found") {
		t.Errorf("SGAC10: second delete users output %q; want %q", out2, "resource sgac08-users not found")
	}
	after := readGroupItem(ctx, t, r, item)
	if len(after) != 0 {
		t.Errorf("SGAC10: second delete users changed the group item; key count: %d", len(after))
	}
}

func runCredentialDeleteToExit(t *testing.T, ctx context.Context, name string) (int, string) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("runCredentialDeleteToExit: TestBinary: %v", err)
	}
	tty, err := dxh.StartTTY(ctx, t.TempDir(), t.TempDir(), bin, "credential", "delete", name)
	if err != nil {
		t.Fatalf("runCredentialDeleteToExit: StartTTY: %v", err)
	}
	code, err := tty.Wait(ctx)
	if err != nil {
		t.Fatalf("runCredentialDeleteToExit: wait: %v", err)
	}
	return code, tty.RawOutput()
}

func resourceInSAGYAML(t *testing.T, sagYAMLPath, name string) bool {
	t.Helper()
	data, err := os.ReadFile(sagYAMLPath)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "\n  "+name+":")
}
