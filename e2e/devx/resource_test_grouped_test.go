//go:build devxe2e

package devx_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	awsTests["SGAC26_ResourceTestGrouped"] = func(t *testing.T, ctx context.Context) {
		SGAC26_ResourceTestGrouped(t, ctx)
	}
}

func SGAC26_ResourceTestGrouped(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureLocalStack(t)

	r := dxh.NewRunner()
	uid := fmt.Sprintf("%d", os.Getuid())
	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)
	sagYAMLPath := filepath.Join(cfgDir, "sag.yaml")

	const pgName = "sag-test-sg-ac26-pg"
	const podmanGroup = "sg-ac26-grp"
	const podmanItem = "sag-test-sg-ac26-grp"
	const podmanRes = "sag-test-sg-ac26-orders"
	const podmanROGroup = "sg-ac26-ro"
	const podmanROItem = "sag-test-sg-ac26-ro"
	const podmanRORes = "sag-test-sg-ac26-absent"
	const awsGroup = "sg-ac26-team"
	const awsItem = "sag-test-sg-ac26-team"
	const awsRes = "sag-test-sg-ac26-team-orders"
	const awsROGroup = "sg-ac26-team-ro"
	const awsROItem = "sag-test-sg-ac26-team-ro"
	const awsRORes = "sag-test-sg-ac26-team-absent"

	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, res := range []string{podmanRes, podmanRORes, awsRes, awsRORes} {
			if resourceInSAGYAML(t, sagYAMLPath, res) {
				deleteViaStartTTY(t, cleanCtx, res)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		for _, item := range []string{podmanItem, podmanROItem} {
			r.Output(cleanCtx, "podman", "secret", "rm", item)
		}
		for _, grp := range []string{podmanGroup, podmanROGroup, awsGroup, awsROGroup} {
			removeGroupFromSAGYAML(t, sagYAMLPath, grp)
		}
		for _, item := range []string{awsItem, awsROItem} {
			if exists, _ := dxh.LocalStackSecretExists(cleanCtx, item); exists {
				_ = dxh.LocalStackDeleteSecret(cleanCtx, item)
			}
		}
	})

	pgDSN, pgErr := dxh.StartAWSTestPostgres(ctx, r, pgName)
	if pgErr != nil {
		t.Fatalf("SGAC26: start postgres: %v", pgErr)
	}
	t.Cleanup(func() {
		_, _ = r.Output(context.Background(), "podman", "stop", pgName)
	})

	addGroupToSAGYAML(t, sagYAMLPath, podmanGroup, podmanItem)
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after podman group add: %v", err)
	}

	code, out := runSAG(t, ctx, []byte(pgDSN),
		"credential", "create", podmanRes,
		"--kind", "postgres",
		"--agent", "pi",
		"--group", podmanGroup,
		"--tls", "disable",
		"--stdin",
	)
	if code != 0 {
		t.Fatalf("SGAC26: credential create podman: exit %d; output: %s", code, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after podman create: %v", err)
	}

	rtOut, rtErr, rtRunErr := runSAGSeparate(t, ctx, "resource", "test", podmanRes)
	if rtRunErr != nil {
		t.Fatalf("SGAC26: resource test podman present key: exit non-zero\nstdout: %s\nstderr: %s", rtOut, rtErr)
	}

	cmd := exec.CommandContext(ctx, "podman", "secret", "create", "--label", "sag.group="+podmanROGroup, podmanROItem, "-")
	cmd.Stdin = strings.NewReader("{}")
	if cmdOut, cmdErr := cmd.CombinedOutput(); cmdErr != nil {
		t.Fatalf("SGAC26: podman secret create %s: %v; output: %s", podmanROItem, cmdErr, cmdOut)
	}
	addReadOnlyGroupToSAGYAML(t, sagYAMLPath, podmanROGroup, podmanROItem)
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after podman ro group add: %v", err)
	}

	code, out = runSAG(t, ctx, nil,
		"credential", "create", podmanRORes,
		"--kind", "postgres",
		"--agent", "pi",
		"--group", podmanROGroup,
		"--existing-key", "orders.conn",
	)
	if code != 0 {
		t.Fatalf("SGAC26: credential create podman ro: exit %d; output: %s", code, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after podman ro create: %v", err)
	}

	_, rtAbsentErr, rtAbsentRunErr := runSAGSeparate(t, ctx, "resource", "test", podmanRORes)
	if rtAbsentRunErr == nil {
		t.Fatalf("SGAC26: resource test podman absent key: expected non-zero exit, got success")
	}
	if !strings.Contains(rtAbsentErr, "key orders.conn not found") {
		t.Errorf("SGAC26: resource test podman absent key: stderr %q; want %q", rtAbsentErr, "key orders.conn not found")
	}

	addAWSGroupToSAGYAML(t, sagYAMLPath, awsGroup, awsItem)
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after aws group add: %v", err)
	}

	code, out = runSAG(t, ctx, []byte(pgDSN),
		"credential", "create", awsRes,
		"--kind", "postgres",
		"--agent", "pi",
		"--group", awsGroup,
		"--tls", "disable",
		"--stdin",
	)
	if code != 0 {
		t.Fatalf("SGAC26: credential create aws: exit %d; output: %s", code, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after aws create: %v", err)
	}

	rtOut, rtErr, rtRunErr = runSAGSeparate(t, ctx, "resource", "test", awsRes)
	if rtRunErr != nil {
		t.Fatalf("SGAC26: resource test aws present key: exit non-zero\nstdout: %s\nstderr: %s", rtOut, rtErr)
	}

	if err := dxh.LocalStackCreateSecret(ctx, awsROItem, "{}"); err != nil {
		t.Fatalf("SGAC26: create aws ro item: %v", err)
	}
	addAWSGroupToSAGYAML(t, sagYAMLPath, awsROGroup, awsROItem)
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after aws ro group add: %v", err)
	}

	code, out = runSAG(t, ctx, nil,
		"credential", "create", awsRORes,
		"--kind", "postgres",
		"--agent", "pi",
		"--group", awsROGroup,
		"--existing-key", "orders.conn",
	)
	if code != 0 {
		t.Fatalf("SGAC26: credential create aws ro: exit %d; output: %s", code, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC26: wait idle after aws ro create: %v", err)
	}

	_, rtAbsentErr, rtAbsentRunErr = runSAGSeparate(t, ctx, "resource", "test", awsRORes)
	if rtAbsentRunErr == nil {
		t.Fatalf("SGAC26: resource test aws absent key: expected non-zero exit, got success")
	}
	if !strings.Contains(rtAbsentErr, "key orders.conn not found") {
		t.Errorf("SGAC26: resource test aws absent key: stderr %q; want %q", rtAbsentErr, "key orders.conn not found")
	}
}

func addReadOnlyGroupToSAGYAML(t *testing.T, sagYAMLPath, group, item string) {
	t.Helper()
	content, err := os.ReadFile(sagYAMLPath)
	if err != nil {
		t.Fatalf("addReadOnlyGroupToSAGYAML: read: %v", err)
	}
	s := string(content)
	groupLine := fmt.Sprintf("    %s:\n      backend: podman\n      item: %s\n", group, item)
	var newContent string
	if strings.Contains(s, "groups:") {
		newContent = strings.Replace(s, "groups:\n", "groups:\n"+groupLine, 1)
	} else if strings.Contains(s, "storage:") {
		newContent = strings.Replace(s, "storage:", "storage:\n  groups:\n"+groupLine, 1)
	} else {
		newContent = s + "\nstorage:\n  groups:\n" + groupLine
	}
	if err := os.WriteFile(sagYAMLPath, []byte(newContent), 0o600); err != nil {
		t.Fatalf("addReadOnlyGroupToSAGYAML: write: %v", err)
	}
}
