//go:build devxe2e

package devx_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	groupTests["SGAC08_CreateGroupedCredential"] = func(t *testing.T, ctx context.Context) {
		SGAC08_CreateGroupedCredential(t, ctx)
	}
}

func SGAC08_CreateGroupedCredential(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureCanary(t)

	r := dxh.NewRunner()
	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)
	sagYAMLPath := filepath.Join(cfgDir, "sag.yaml")
	const item = "sag-test-sg-personal"
	const group = "personal"

	addGroupToSAGYAML(t, sagYAMLPath, group, item)

	uid := fmt.Sprintf("%d", os.Getuid())
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC08: wait idle: %v", err)
	}

	port, err := canaryPGPort(ctx, r)
	if err != nil {
		t.Fatalf("SGAC08: canary port: %v", err)
	}
	canary := dxh.ActiveCanaryParts
	dsn := (&url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(canary.User, canary.Password),
		Host:   "host.containers.internal:" + port,
		Path:   "/" + canary.Database,
	}).String()

	code, out := runSAGWithInput(t, ctx, []byte(dsn),
		"credential", "create", "sgac08-orders",
		"--kind", "postgres",
		"--agent", "pi",
		"--group", group,
		"--tls", "disable",
		"--stdin",
	)
	if code != 0 {
		t.Fatalf("SGAC08: create orders exit %d; output: %s", code, out)
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("SGAC08: wait idle after orders: %v", err)
	}

	code, out = runSAGWithInput(t, ctx, []byte(dsn),
		"credential", "create", "sgac08-users",
		"--kind", "postgres",
		"--agent", "pi",
		"--group", group,
		"--tls", "disable",
		"--stdin",
	)
	if code != 0 {
		t.Fatalf("SGAC08: create users exit %d; output: %s", code, out)
	}

	groupContent := readGroupItem(ctx, t, r, item)
	if _, ok := groupContent["sgac08-orders.conn"]; !ok {
		t.Errorf("SGAC08: sgac08-orders.conn missing from group item; keys: %v", sortedKeys(groupContent))
	}
	if _, ok := groupContent["sgac08-users.conn"]; !ok {
		t.Errorf("SGAC08: sgac08-users.conn missing from group item; keys: %v", sortedKeys(groupContent))
	}

	yamlData, err := os.ReadFile(sagYAMLPath)
	if err != nil {
		t.Fatalf("SGAC08: read sag.yaml: %v", err)
	}
	yamlStr := string(yamlData)
	if !strings.Contains(yamlStr, "secret:"+item+"#sgac08-orders.conn") {
		t.Errorf("SGAC08: sag.yaml missing grouped ref for orders; yaml:\n%s", yamlStr)
	}
	if !strings.Contains(yamlStr, "secret:"+item+"#sgac08-users.conn") {
		t.Errorf("SGAC08: sag.yaml missing grouped ref for users; yaml:\n%s", yamlStr)
	}

	labelOut, err := r.Output(ctx, "podman", "secret", "inspect", item, "--format", `{{range $k, $v := .Spec.Labels}}{{$k}}={{$v}} {{end}}`)
	if err != nil {
		t.Fatalf("SGAC08: inspect labels: %v", err)
	}
	labels := strings.TrimSpace(string(labelOut))
	if !strings.Contains(labels, "sag.group="+group) {
		t.Errorf("SGAC08: label sag.group=%s missing; got: %s", group, labels)
	}
	for _, p := range strings.Fields(labels) {
		if !strings.HasPrefix(p, "sag.group=") {
			t.Errorf("SGAC08: unexpected label %q; item must have only sag.group label", p)
		}
	}
}

func addGroupToSAGYAML(t *testing.T, sagYAMLPath, group, item string) {
	t.Helper()
	data, err := os.ReadFile(sagYAMLPath)
	if err != nil {
		t.Fatalf("addGroupToSAGYAML: read: %v", err)
	}
	content := string(data)
	if strings.Contains(content, "groups:") && strings.Contains(content, group+":") {
		return
	}
	var newContent string
	if strings.Contains(content, "storage:") {
		groupEntry := fmt.Sprintf("\n  groups:\n    %s:\n      backend: podman\n      item: %s\n      writable: true\n", group, item)
		newContent = strings.Replace(content, "storage:", "storage:"+groupEntry, 1)
	} else {
		newContent = content + fmt.Sprintf("\nstorage:\n  groups:\n    %s:\n      backend: podman\n      item: %s\n      writable: true\n", group, item)
	}
	if err := os.WriteFile(sagYAMLPath, []byte(newContent), 0o600); err != nil {
		t.Fatalf("addGroupToSAGYAML: write: %v", err)
	}
}

func removeGroupFromSAGYAML(t *testing.T, sagYAMLPath, group string) {
	t.Helper()
	data, err := os.ReadFile(sagYAMLPath)
	if err != nil {
		return
	}
	lines := strings.Split(string(data), "\n")
	var out []string
	skip := false
	for _, line := range lines {
		if strings.TrimSpace(line) == group+":" && skip == false {
			skip = true
			continue
		}
		if skip && (strings.HasPrefix(line, "    ") || strings.TrimSpace(line) == "") {
			if strings.HasPrefix(line, "    ") {
				continue
			}
		}
		skip = false
		out = append(out, line)
	}
	_ = os.WriteFile(sagYAMLPath, []byte(strings.Join(out, "\n")), 0o600)
}

func readGroupItem(ctx context.Context, t *testing.T, r dxh.Runner, item string) map[string]string {
	t.Helper()
	out, err := r.Output(ctx, "podman", "secret", "inspect", "--showsecret", item, "--format", "{{.SecretData}}")
	if err != nil {
		t.Fatalf("readGroupItem %s: %v", item, err)
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &m); err != nil {
		t.Fatalf("readGroupItem %s: JSON parse failed; %d bytes received", item, len(out))
	}
	return m
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
