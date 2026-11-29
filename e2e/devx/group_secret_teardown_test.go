//go:build devxe2e

package devx_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	groupTests["SGAC17_TeardownGroupSecrets"] = func(t *testing.T, ctx context.Context) {
		SGAC17_TeardownGroupSecrets(t, ctx)
	}
}

func SGAC17_TeardownGroupSecrets(t *testing.T, ctx context.Context) {
	t.Helper()

	r := dxh.NewRunner()
	const item = "sag-group-e2e"
	const group = "e2e"

	r.Output(ctx, "podman", "secret", "rm", item)

	cmd := exec.CommandContext(ctx, "podman", "secret", "create", "--label", "sag.group="+group, item, "-")
	cmd.Stdin = strings.NewReader("{}")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("SGAC17: create %s: %v; output: %s", item, err, out)
	}

	home := os.Getenv("HOME")
	uid := fmt.Sprintf("%d", os.Getuid())
	teardownCfg := dxh.TeardownConfig{Home: home, UID: uid}
	dxh.Teardown(ctx, r, teardownCfg)

	out, _ := r.Output(ctx, "podman", "secret", "ls", "--filter", "name=^"+item+"$", "--format", "{{.Name}}")
	if name := strings.TrimSpace(string(out)); name != "" {
		t.Fatalf("SGAC17: secret %s still exists after teardown", item)
	}
}
