//go:build devxe2e

package devx_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	awsTests["SGAC21_AWSGroupCredential"] = func(t *testing.T, ctx context.Context) {
		SGAC21_AWSGroupCredential(t, ctx)
	}
}

func SGAC21_AWSGroupCredential(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureLocalStack(t)

	r := dxh.NewRunner()
	uid := fmt.Sprintf("%d", os.Getuid())
	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)
	sagYAMLPath := filepath.Join(cfgDir, "sag.yaml")

	const group = "sg-ac21-team"
	const item = "sag-test-sg-ac21-team"
	const resName = "sag-test-sg-ac21-orders"

	t.Cleanup(func() {
		cleanCtx := context.Background()
		if resourceInSAGYAML(t, sagYAMLPath, resName) {
			deleteViaStartTTY(t, cleanCtx, resName)
			_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
		}
		if exists, _ := dxh.LocalStackSecretExists(cleanCtx, item); exists {
			_ = dxh.LocalStackDeleteSecret(cleanCtx, item)
		}
		removeStorageGroup(t, sagYAMLPath, group)
	})

	addStorageGroup(t, sagYAMLPath, group, storageGroup{backend: "aws-sm", item: item, writable: true})
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC21: wait idle after group add: %v", err)
	}

	code, out := runSAG(t, ctx, []byte("postgres://sgac21user@host.containers.internal:5432/sgac21db"),
		"credential", "create", resName,
		"--kind", "postgres",
		"--agent", "pi",
		"--group", group,
		"--tls", "disable",
		"--stdin",
		"--accept-failed-check",
	)
	if code != 0 {
		t.Fatalf("SGAC21: credential create exit %d; output: %s", code, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC21: wait idle after create: %v", err)
	}

	keys, err := dxh.LocalStackGetSecretKeys(ctx, item)
	if err != nil {
		t.Fatalf("SGAC21: read group item: %v", err)
	}
	wantKey := resName + ".conn"
	if !awsKeyIn(keys, wantKey) {
		t.Errorf("SGAC21: key %q not in item; keys: %v", wantKey, keys)
	}

	yamlData, err := os.ReadFile(sagYAMLPath)
	if err != nil {
		t.Fatalf("SGAC21: read sag.yaml: %v", err)
	}
	wantRef := "aws-sm:" + item + "#" + wantKey
	if !strings.Contains(string(yamlData), wantRef) {
		t.Errorf("SGAC21: sag.yaml missing ref %q", wantRef)
	}

	tags, err := dxh.LocalStackTags(ctx, item)
	if err != nil {
		t.Fatalf("SGAC21: read tags: %v", err)
	}
	if v := tags["sag.group"]; v != group {
		t.Errorf("SGAC21: tag sag.group=%q; want %q", v, group)
	}
	if len(tags) != 1 {
		t.Errorf("SGAC21: got %d tags, want 1; tag keys: %v", len(tags), awsSortedKeys(tags))
	}

	code, tty := deleteViaStartTTY(t, ctx, resName)
	if code != 0 {
		t.Fatalf("SGAC21: delete exit %d; output: %s", code, tty.RawOutput())
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC21: wait idle after delete: %v", err)
	}

	keysAfter, err := dxh.LocalStackGetSecretKeys(ctx, item)
	if err != nil {
		t.Fatalf("SGAC21: read group item after delete: %v", err)
	}
	if len(keysAfter) != 0 {
		t.Errorf("SGAC21: item not empty after delete; keys: %v", keysAfter)
	}

	exists, err := dxh.LocalStackSecretExists(ctx, item)
	if err != nil {
		t.Fatalf("SGAC21: check item exists: %v", err)
	}
	if !exists {
		t.Error("SGAC21: item must still exist after deleting last resource")
	}
}

func awsKeyIn(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

func awsSortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
