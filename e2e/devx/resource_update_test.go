//go:build devxe2e

package devx_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func init() {
	updateTests["DXAC57_UpdateDescription"] = func(t *testing.T, ctx context.Context) {
		DXAC57_UpdateDescription(t, ctx)
	}
	updateTests["DXAC58_UpdateVia"] = func(t *testing.T, ctx context.Context) {
		DXAC58_UpdateVia(t, ctx)
	}
	updateTests["DXAC59_UpdateAgent"] = func(t *testing.T, ctx context.Context) {
		DXAC59_UpdateAgent(t, ctx)
	}
	updateTests["DXAC60_UpdateViaMissingDep"] = func(t *testing.T, ctx context.Context) {
		DXAC60_UpdateViaMissingDep(t, ctx)
	}
	updateTests["DXAC61_UpdateFlagConflicts"] = func(t *testing.T, ctx context.Context) {
		DXAC61_UpdateFlagConflicts(t, ctx)
	}
	updateTests["DXAC62_UpdateRollbackOnResourceTest"] = func(t *testing.T, ctx context.Context) {
		DXAC62_UpdateRollbackOnResourceTest(t, ctx)
	}
	updateTests["DXAC63_UpdateRename"] = func(t *testing.T, ctx context.Context) {
		DXAC63_UpdateRename(t, ctx)
	}
	updateTests["DXAC64_UpdateRenameNoTerminal"] = func(t *testing.T, ctx context.Context) {
		DXAC64_UpdateRenameNoTerminal(t, ctx)
	}
	updateTests["DXAC65_UpdateRenameConflicts"] = func(t *testing.T, ctx context.Context) {
		DXAC65_UpdateRenameConflicts(t, ctx)
	}
	updateTests["DXAC66_UpdateRenameGroup"] = func(t *testing.T, ctx context.Context) {
		DXAC66_UpdateRenameGroup(t, ctx)
	}
	updateTests["DXAC67_UpdateRenameRollbackAfterServiceStart"] = func(t *testing.T, ctx context.Context) {
		DXAC67_UpdateRenameRollbackAfterServiceStart(t, ctx)
	}
	updateTests["DXAC68_UpdateRenameDeleteOldFails"] = func(t *testing.T, ctx context.Context) {
		DXAC68_UpdateRenameDeleteOldFails(t, ctx)
	}
	updateTests["DXAC69_UpdateRenameAdoptsUnowned"] = func(t *testing.T, ctx context.Context) {
		DXAC69_UpdateRenameAdoptsUnowned(t, ctx)
	}
	updateTests["DXAC70_UpdateRenameAWS"] = func(t *testing.T, ctx context.Context) {
		DXAC70_UpdateRenameAWS(t, ctx)
	}
	updateTests["DXAC71_UpdateRenameWithFlags"] = func(t *testing.T, ctx context.Context) {
		DXAC71_UpdateRenameWithFlags(t, ctx)
	}
	updateTests["DXAC72_UpdateNoValueLeak"] = func(t *testing.T, ctx context.Context) {
		DXAC72_UpdateNoValueLeak(t, ctx)
	}
}

type podmanRecord struct {
	Argv []string          `json:"argv"`
	Env  map[string]string `json:"env"`
}

func readPodmanRecords(t *testing.T, shimDir string) []podmanRecord {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(shimDir, "stub_records.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read stub_records.json: %v", err)
	}
	var records []podmanRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec podmanRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("parse stub_records.json line: %v", err)
		}
		records = append(records, rec)
	}
	return records
}

func makeUpdateResource(t *testing.T, ctx context.Context, name string) {
	t.Helper()
	r := dxh.NewRunner()
	port, err := canaryPGPort(ctx, r)
	if err != nil {
		t.Fatalf("%s: canaryPGPort: %v", name, err)
	}
	canary := dxh.ActiveCanaryParts
	dsn := "postgres://" + canary.User + ":" + canary.Password + "@host.containers.internal:" + port + "/" + canary.Database
	code, out := runSAG(t, ctx, []byte(dsn),
		"credential", "create", name,
		"--kind", "postgres",
		"--agent", "pi",
		"--stdin",
		"--tls", "disable",
	)
	if code != 0 {
		t.Fatalf("%s: create exit %d; output: %s", name, code, out)
	}
}

func renameViaStartTTY(t *testing.T, ctx context.Context, name, newName string, extraArgs ...string) (int, *dxh.TTY) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("renameViaStartTTY: TestBinary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()
	args := append([]string{"credential", "update", name, "--rename", newName}, extraArgs...)
	tty, err := dxh.StartTTY(ctx, groupDir, binDir, bin, args...)
	if err != nil {
		t.Fatalf("renameViaStartTTY: StartTTY: %v", err)
	}
	if err := tty.Expect(ctx, "type the new name to confirm"); err != nil {
		t.Fatalf("renameViaStartTTY: expect prompt: %v\noutput: %s", err, tty.RawOutput())
	}
	if err := tty.Send(newName + "\n"); err != nil {
		t.Fatalf("renameViaStartTTY: send name: %v", err)
	}
	code, err := tty.Wait(ctx)
	if err != nil {
		t.Fatalf("renameViaStartTTY: wait: %v", err)
	}
	return code, tty
}

func renameViaStartTTYRecorded(t *testing.T, ctx context.Context, name, newName string, extraArgs ...string) (int, *dxh.TTY, string) {
	t.Helper()
	root, err := dxh.RepoRoot()
	if err != nil {
		t.Fatalf("renameViaStartTTYRecorded: RepoRoot: %v", err)
	}
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("renameViaStartTTYRecorded: TestBinary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()
	if err := dxh.BuildPodmanShim(root, binDir); err != nil {
		t.Fatalf("renameViaStartTTYRecorded: BuildPodmanShim: %v", err)
	}
	args := append([]string{"credential", "update", name, "--rename", newName}, extraArgs...)
	tty, err := dxh.StartTTY(ctx, groupDir, binDir, bin, args...)
	if err != nil {
		t.Fatalf("renameViaStartTTYRecorded: StartTTY: %v", err)
	}
	if err := tty.Expect(ctx, "type the new name to confirm"); err != nil {
		t.Fatalf("renameViaStartTTYRecorded: expect prompt: %v\noutput: %s", err, tty.RawOutput())
	}
	if err := tty.Send(newName + "\n"); err != nil {
		t.Fatalf("renameViaStartTTYRecorded: send name: %v", err)
	}
	code, err := tty.Wait(ctx)
	if err != nil {
		t.Fatalf("renameViaStartTTYRecorded: wait: %v", err)
	}
	return code, tty, binDir
}

func inspectJSON(t *testing.T, ctx context.Context, name string) map[string]any {
	t.Helper()
	out, err := runSAGOutput(t, ctx, "credential", "inspect", name, "--json")
	if err != nil {
		t.Fatalf("credential inspect %s --json: %v", name, err)
	}
	var result map[string]any
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("credential inspect %s --json: parse: %v", name, err)
	}
	return result
}

func yamlSHA(t *testing.T, home string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dxh.CfgDir(home), "sag.yaml"))
	if err != nil {
		t.Fatalf("read sag.yaml: %v", err)
	}
	return sha256.Sum256(data)
}

func DXAC57_UpdateDescription(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC57: wait idle: %v", err)
	}

	canary := dxh.ActiveCanaryParts

	code, combined := runSAG(t, ctx, nil,
		"credential", "update", "canary", "--description", "dxac57-desc",
	)
	if code != 0 {
		t.Fatalf("DXAC57: update exit %d; output: %s", code, combined)
	}
	if !strings.Contains(combined, "ok canary; SAG restarted") {
		t.Fatalf("DXAC57: output missing 'ok canary; SAG restarted'; got: %s", combined)
	}

	for _, part := range []string{canary.Password, canary.Host, canary.User, canary.Database} {
		if part != "" && strings.Contains(combined, part) {
			t.Fatalf("DXAC57: output contains credential part")
		}
	}

	result := inspectJSON(t, ctx, "canary")
	if desc, _ := result["description"].(string); desc != "dxac57-desc" {
		t.Fatalf("DXAC57: description = %q; want %q", desc, "dxac57-desc")
	}
}

func DXAC58_UpdateVia(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC58: wait idle: %v", err)
	}

	pgPublish, err := dxh.PublishAddr(ctx, r)
	if err != nil {
		t.Fatalf("DXAC58: publish addr: %v", err)
	}
	canaryPort, err := canaryPGPort(ctx, r)
	if err != nil {
		t.Fatalf("DXAC58: canary port: %v", err)
	}
	pgHostAddr := net.JoinHostPort(pgPublish, canaryPort)

	oidcLn := listenOnRandomPort(t)
	ssoLn := listenOnRandomPort(t)
	ssmAPILn := listenOnRandomPort(t)
	proxyLn := listenOnRandomPort(t)

	var oidcCalls atomic.Int64
	oidcSrv := startFakeOIDCServer(t, oidcLn, &oidcCalls)
	ssoSrv := startFakeSSOServer(t, ssoLn)
	proxy, _ := startFakeSSMAgentProxy(t, proxyLn, pgHostAddr)
	proxyPort := portFromAddr(proxy.Listener.Addr())
	ssmAPISrv := startFakeSSMAPIServer(t, ssmAPILn, proxyPort)
	t.Cleanup(func() {
		oidcSrv.Close()
		ssoSrv.Close()
		ssmAPISrv.Close()
		proxy.Close()
	})

	oidcURL := "http://host.containers.internal:" + portFromAddr(oidcSrv.Listener.Addr())
	t.Setenv("SAG_TEST_AWS_ENDPOINT_SSO_OIDC", oidcURL)
	t.Setenv("SAG_TEST_AWS_ENDPOINT_SSO", "http://host.containers.internal:"+portFromAddr(ssoSrv.Listener.Addr()))
	t.Setenv("SAG_TEST_AWS_ENDPOINT_SSM", "http://host.containers.internal:"+portFromAddr(ssmAPISrv.Listener.Addr()))

	ssoJSON := buildSSOSecretJSON(t, oidcURL)
	depSecret := dxh.SuiteNames().DepSecret("dp29-bastion")
	if err := createPodmanSecret(ctx, r, depSecret, ssoJSON); err != nil {
		t.Fatalf("DXAC58: create dep secret: %v", err)
	}
	t.Cleanup(func() {
		r.Output(context.Background(), "podman", "secret", "rm", depSecret)
	})

	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")
	origYAML, readErr := os.ReadFile(sagYAMLPath)
	if readErr != nil {
		t.Fatalf("DXAC58: read sag.yaml: %v", readErr)
	}
	t.Cleanup(func() {
		cctx := context.Background()
		if wErr := os.WriteFile(sagYAMLPath, origYAML, 0o644); wErr != nil {
			t.Logf("DXAC58: restore sag.yaml: %v", wErr)
		}
		if _, sErr := runSAGOutput(t, cctx, "service", "stop"); sErr != nil {
			t.Logf("DXAC58: cleanup service stop: %v", sErr)
		}
		if _, sErr := runSAGOutput(t, cctx, "service", "start"); sErr != nil {
			t.Logf("DXAC58: cleanup service start: %v", sErr)
		}
		_ = dxh.WaitLaunchAgentIdle(cctx, r, uid)
	})

	if err := addDependencyToSAGYAML(sagYAMLPath); err != nil {
		t.Fatalf("DXAC58: add dep to sag.yaml: %v", err)
	}

	out, svcErr := runSAGOutput(t, ctx, "service", "stop")
	if svcErr != nil {
		t.Fatalf("DXAC58: service stop: %v\n%s", svcErr, out)
	}
	out, svcErr = runSAGOutput(t, ctx, "service", "start")
	if svcErr != nil {
		t.Fatalf("DXAC58: service start: %v\n%s", svcErr, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC58: wait idle after restart: %v", err)
	}

	const depName = "dp29-bastion"

	t.Run("set_via", func(t *testing.T) {
		code, out := runSAG(t, ctx, nil,
			"credential", "update", "canary", "--via", depName,
		)
		if code != 0 {
			t.Fatalf("DXAC58: update --via exit %d; output: %s", code, out)
		}
		data, err := os.ReadFile(sagYAMLPath)
		if err != nil {
			t.Fatalf("DXAC58: read sag.yaml: %v", err)
		}
		if !strings.Contains(string(data), depName) {
			t.Fatalf("DXAC58: sag.yaml does not contain dep %q after --via", depName)
		}
		if _, err := r.Output(ctx, "podman", "exec", dxh.SuiteNames().Container(), "sag", "resource", "test", "canary"); err != nil {
			t.Fatalf("DXAC58: resource test after --via: %v", err)
		}
	})

	t.Run("remove_via", func(t *testing.T) {
		code, out := runSAG(t, ctx, nil,
			"credential", "update", "canary", "--no-via",
		)
		if code != 0 {
			t.Fatalf("DXAC58: update --no-via exit %d; output: %s", code, out)
		}
		if _, err := r.Output(ctx, "podman", "exec", dxh.SuiteNames().Container(), "sag", "resource", "test", "canary"); err != nil {
			t.Fatalf("DXAC58: resource test after --no-via: %v", err)
		}
		doc := readSAGYAMLNode(t, sagYAMLPath)
		resources := findMappingValue(doc, "resources")
		if resources == nil {
			t.Fatalf("DXAC58: no resources in sag.yaml after --no-via")
		}
		canaryNode := findMappingValue(resources, "canary")
		if canaryNode == nil {
			t.Fatalf("DXAC58: canary resource missing from sag.yaml after --no-via")
		}
		viaNode := findMappingValue(canaryNode, "via")
		if viaNode != nil && len(viaNode.Content) > 0 {
			t.Fatalf("DXAC58: via field not empty after --no-via; got %d entries", len(viaNode.Content))
		}
	})
}

func DXAC59_UpdateAgent(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC59: wait idle: %v", err)
	}

	t.Run("single_agent", func(t *testing.T) {
		code, out := runSAG(t, ctx, nil,
			"credential", "update", "canary", "--agent", "new-sub",
		)
		if code != 0 {
			t.Fatalf("DXAC59: single agent update exit %d; output: %s", code, out)
		}
		result := inspectJSON(t, ctx, "canary")
		agents, _ := result["agents"].([]any)
		if len(agents) != 1 || agents[0] != "new-sub" {
			t.Fatalf("DXAC59: agents = %v; want [new-sub]", agents)
		}
	})

	t.Run("two_agents", func(t *testing.T) {
		code, out := runSAG(t, ctx, nil,
			"credential", "update", "canary", "--agent", "sub-a", "--agent", "sub-b",
		)
		if code != 0 {
			t.Fatalf("DXAC59: two agent update exit %d; output: %s", code, out)
		}
		result := inspectJSON(t, ctx, "canary")
		agents, _ := result["agents"].([]any)
		agentSet := map[string]bool{}
		for _, a := range agents {
			if s, ok := a.(string); ok {
				agentSet[s] = true
			}
		}
		if !agentSet["sub-a"] || !agentSet["sub-b"] {
			t.Fatalf("DXAC59: agents = %v; want [sub-a sub-b]", agents)
		}
		if agentSet["new-sub"] {
			t.Fatalf("DXAC59: original agent new-sub still present in %v", agents)
		}
	})

	t.Run("no_value_exit2", func(t *testing.T) {
		code, _ := runSAG(t, ctx, nil,
			"credential", "update", "canary", "--agent",
		)
		if code != 2 {
			t.Fatalf("DXAC59: --agent with no value: exit %d; want 2", code)
		}
		if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
			t.Fatalf("DXAC59: wait idle: %v", err)
		}
	})
}

func DXAC60_UpdateViaMissingDep(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC60: wait idle: %v", err)
	}

	home := os.Getenv("HOME")
	before := yamlSHA(t, home)

	code, combined := runSAG(t, ctx, nil,
		"credential", "update", "canary", "--via", "unknown-dep",
	)
	if code != 1 {
		t.Fatalf("DXAC60: exit %d; want 1; output: %s", code, combined)
	}
	if !strings.Contains(combined, "dependency unknown-dep not found") {
		t.Fatalf("DXAC60: output %q missing exact error text", combined)
	}

	after := yamlSHA(t, home)
	if before != after {
		t.Fatalf("DXAC60: sag.yaml changed after rejected --via")
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC60: wait idle after check: %v", err)
	}
}

func DXAC61_UpdateFlagConflicts(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	home := os.Getenv("HOME")

	t.Run("via_and_no_via", func(t *testing.T) {
		before := yamlSHA(t, home)
		code, _ := runSAG(t, ctx, nil,
			"credential", "update", "canary", "--via", "x", "--no-via",
		)
		if code != 2 {
			t.Fatalf("DXAC61: --via + --no-via: exit %d; want 2", code)
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC61: sag.yaml changed on flag conflict")
		}
	})

	t.Run("no_flags", func(t *testing.T) {
		before := yamlSHA(t, home)
		code, _ := runSAG(t, ctx, nil,
			"credential", "update", "canary",
		)
		if code != 2 {
			t.Fatalf("DXAC61: no flags: exit %d; want 2", code)
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC61: sag.yaml changed with no flags")
		}
	})

	t.Run("rename_bad_pattern", func(t *testing.T) {
		before := yamlSHA(t, home)
		code, _ := runSAG(t, ctx, nil,
			"credential", "update", "canary", "--rename", "INVALID_NAME!",
		)
		if code != 2 {
			t.Fatalf("DXAC61: bad rename pattern: exit %d; want 2", code)
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC61: sag.yaml changed on bad rename pattern")
		}
	})
}

func DXAC62_UpdateRollbackOnResourceTest(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC62: wait idle: %v", err)
	}

	const name = "upd62"
	makeUpdateResource(t, ctx, name)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		if resourceInSAGYAML(t, filepath.Join(dxh.CfgDir(os.Getenv("HOME")), "sag.yaml"), name) {
			deleteViaStartTTY(t, cleanCtx, name)
		}
	})

	home := os.Getenv("HOME")
	before := yamlSHA(t, home)

	code, combined := runSAGWithEnv(t, ctx, nil,
		[]string{"SAG_TEST_FAIL_CRED_UPDATE_RESOURCE_TEST=1"},
		"credential", "update", name, "--description", "changed",
	)
	if code != 1 {
		t.Fatalf("DXAC62: hook rollback: exit %d; want 1; output: %s", code, combined)
	}
	if !strings.Contains(combined, "test hook: fail at step 7") {
		t.Fatalf("DXAC62: output missing hook message; got: %s", combined)
	}

	after := yamlSHA(t, home)
	if before != after {
		t.Fatalf("DXAC62: sag.yaml SHA mismatch after rollback")
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC62: wait idle after rollback: %v", err)
	}

	caPath := filepath.Join(dxh.CfgDir(home), "ca.pem")
	if err := healthzOK(ctx, caPath); err != nil {
		t.Fatalf("DXAC62: /healthz after rollback: %v", err)
	}
}

func DXAC63_UpdateRename(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC63: wait idle: %v", err)
	}

	const oldName = "upd63"
	const newName = "upd63-renamed"
	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	makeUpdateResource(t, ctx, oldName)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, n := range []string{oldName, newName} {
			if resourceInSAGYAML(t, sagYAMLPath, n) {
				deleteViaStartTTY(t, cleanCtx, n)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		for _, sn := range []string{
			dxh.SuiteNames().ResConnSecret(oldName),
			dxh.SuiteNames().ResConnSecret(newName),
		} {
			if secretExists(cleanCtx, t, sn) {
				_, _ = r.Output(cleanCtx, "podman", "secret", "rm", sn)
			}
		}
	})

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC63: wait idle before rename: %v", err)
	}

	code, tty, shimDir63 := renameViaStartTTYRecorded(t, ctx, oldName, newName)
	if code != 0 {
		t.Fatalf("DXAC63: rename exit %d; want 0; output: %s", code, tty.RawOutput())
	}

	out := tty.RawOutput()
	wantApproval := "warn approval record for " + oldName + " stays under the old name; run sag extension approve " + newName
	if !strings.Contains(out, wantApproval) {
		t.Fatalf("DXAC63: output missing approval warn line; got: %s", out)
	}
	wantAudit := "warn audit log entries for " + oldName + " keep the old resource name"
	if !strings.Contains(out, wantAudit) {
		t.Fatalf("DXAC63: output missing audit warn line; got: %s", out)
	}
	if strings.Contains(out, "--showsecret") {
		t.Fatalf("DXAC63: output contains --showsecret")
	}

	podmanRecs63 := readPodmanRecords(t, shimDir63)
	for i, rec := range podmanRecs63 {
		for j, arg := range rec.Argv {
			if arg == "--showsecret" && j > 0 && rec.Argv[j-1] == "inspect" {
				t.Fatalf("DXAC63: record %d argv contains --showsecret with secret inspect", i)
			}
		}
	}

	if _, err := runSAGOutput(t, ctx, "credential", "inspect", newName, "--json"); err != nil {
		t.Fatalf("DXAC63: inspect new name failed: %v", err)
	}

	_, inspectOldErr := runSAGOutput(t, ctx, "credential", "inspect", oldName, "--json")
	if inspectOldErr == nil {
		t.Fatalf("DXAC63: inspect old name succeeded; want failure")
	}

	newConn := dxh.SuiteNames().ResConnSecret(newName)
	oldConn := dxh.SuiteNames().ResConnSecret(oldName)

	if !secretExists(ctx, t, newConn) {
		t.Fatalf("DXAC63: new secret %s missing", newConn)
	}
	if secretExists(ctx, t, oldConn) {
		t.Fatalf("DXAC63: old secret %s still exists", oldConn)
	}

	if podmanSecretLabel(ctx, t, newConn, "sag.resource") != newName {
		t.Fatalf("DXAC63: label sag.resource on %s != %q", newConn, newName)
	}
	if podmanSecretLabel(ctx, t, newConn, "sag.kind") == "" {
		t.Fatalf("DXAC63: label sag.kind on %s is empty", newConn)
	}
	if podmanSecretLabel(ctx, t, newConn, "sag.role") != "connection" {
		t.Fatalf("DXAC63: label sag.role on %s != connection", newConn)
	}

	if _, err := r.Output(ctx, "podman", "exec", dxh.SuiteNames().Container(), "sag", "resource", "test", newName); err != nil {
		t.Fatalf("DXAC63: resource test %s: %v", newName, err)
	}

	daemonLogs, err := r.Output(ctx, "podman", "logs", dxh.SuiteNames().Container())
	if err != nil {
		t.Fatalf("DXAC63: podman logs %s: %v", dxh.SuiteNames().Container(), err)
	}
	if strings.Contains(string(daemonLogs), "--showsecret") {
		t.Fatalf("DXAC63: daemon log contains --showsecret")
	}
}

func DXAC64_UpdateRenameNoTerminal(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC64: wait idle: %v", err)
	}

	const name = "upd64"
	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	makeUpdateResource(t, ctx, name)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		if resourceInSAGYAML(t, sagYAMLPath, name) {
			deleteViaStartTTY(t, cleanCtx, name)
		}
	})

	connSecret := dxh.SuiteNames().ResConnSecret(name)

	t.Run("no_terminal_exit3", func(t *testing.T) {
		before := yamlSHA(t, home)
		code, _ := runSAGSetsid(t, ctx, nil, "credential", "update", name, "--rename", name+"-nt")
		if code != 3 {
			t.Fatalf("DXAC64: no terminal: exit %d; want 3", code)
		}
		if !secretExists(ctx, t, connSecret) {
			t.Fatalf("DXAC64: conn secret missing after refused rename")
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC64: sag.yaml changed after no-terminal refusal")
		}
		if !resourceInSAGYAML(t, sagYAMLPath, name) {
			t.Fatalf("DXAC64: resource %s missing from sag.yaml after no-terminal refusal", name)
		}
	})

	t.Run("wrong_confirmation_exit3", func(t *testing.T) {
		before := yamlSHA(t, home)
		bin, err := dxh.TestBinary()
		if err != nil {
			t.Fatalf("DXAC64: TestBinary: %v", err)
		}
		groupDir := t.TempDir()
		binDir := t.TempDir()
		tty, err := dxh.StartTTY(ctx, groupDir, binDir, bin, "credential", "update", name, "--rename", name+"-wc")
		if err != nil {
			t.Fatalf("DXAC64: StartTTY: %v", err)
		}
		if err := tty.Expect(ctx, "type the new name to confirm"); err != nil {
			t.Fatalf("DXAC64: expect prompt: %v\noutput: %s", err, tty.RawOutput())
		}
		if err := tty.Send("WRONG-NAME\n"); err != nil {
			t.Fatalf("DXAC64: send wrong name: %v", err)
		}
		code, err := tty.Wait(ctx)
		if err != nil {
			t.Fatalf("DXAC64: wait: %v", err)
		}
		if code != 3 {
			t.Fatalf("DXAC64: wrong confirmation: exit %d; want 3; output: %s", code, tty.RawOutput())
		}
		if !secretExists(ctx, t, connSecret) {
			t.Fatalf("DXAC64: conn secret missing after wrong confirmation")
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC64: sag.yaml changed after wrong confirmation")
		}
		if !resourceInSAGYAML(t, sagYAMLPath, name) {
			t.Fatalf("DXAC64: resource %s missing from sag.yaml after wrong confirmation", name)
		}
	})
}

func DXAC65_UpdateRenameConflicts(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC65: wait idle: %v", err)
	}

	const name = "upd65"
	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	makeUpdateResource(t, ctx, name)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		if resourceInSAGYAML(t, sagYAMLPath, name) {
			deleteViaStartTTY(t, cleanCtx, name)
		}
	})

	t.Run("existing_resource_name", func(t *testing.T) {
		before := yamlSHA(t, home)
		code, combined := runSAGSetsid(t, ctx, nil,
			"credential", "update", name, "--rename", "canary",
		)
		if code != 1 {
			t.Fatalf("DXAC65: existing resource: exit %d; want 1; output: %s", code, combined)
		}
		want := "resource canary exists; run sag credential delete canary first"
		if !strings.Contains(combined, want) {
			t.Fatalf("DXAC65: output %q missing %q", combined, want)
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC65: sag.yaml changed on conflict")
		}
	})

	t.Run("existing_secret_name", func(t *testing.T) {
		conflictSecret := dxh.SuiteNames().ResConnSecret("upd65-conflict")
		cmd := exec.CommandContext(ctx, "podman", "secret", "create", conflictSecret, "-")
		cmd.Stdin = strings.NewReader("placeholder")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("DXAC65: create conflict secret: %v; output: %s", err, out)
		}
		t.Cleanup(func() {
			_, _ = dxh.NewRunner().Output(context.Background(), "podman", "secret", "rm", conflictSecret)
		})

		before := yamlSHA(t, home)
		code, combined := runSAGSetsid(t, ctx, nil,
			"credential", "update", name, "--rename", "upd65-conflict",
		)
		if code != 1 {
			t.Fatalf("DXAC65: secret conflict: exit %d; want 1; output: %s", code, combined)
		}
		want := "secret " + conflictSecret + " exists; rename conflict"
		if !strings.Contains(combined, want) {
			t.Fatalf("DXAC65: output %q missing %q", combined, want)
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC65: sag.yaml changed on secret conflict")
		}
	})

	t.Run("config_check_failure", func(t *testing.T) {
		before := yamlSHA(t, home)
		code, combined := runSAGSetsid(t, ctx, nil,
			"credential", "update", name, "--rename", "upd65-cfgfail", "--via", "nonexistent-dep-ac65",
		)
		if code != 1 {
			t.Fatalf("DXAC65: config check fail: exit %d; want 1; output: %s", code, combined)
		}
		if yamlSHA(t, home) != before {
			t.Fatalf("DXAC65: sag.yaml changed on config check failure")
		}
		if secretExists(ctx, t, dxh.SuiteNames().ResConnSecret("upd65-cfgfail")) {
			t.Fatalf("DXAC65: new secret created before config check failure")
		}
	})

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC65: wait idle: %v", err)
	}
}

func DXAC66_UpdateRenameGroup(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC66: wait idle: %v", err)
	}

	home := os.Getenv("HOME")
	cfgDir := dxh.CfgDir(home)
	sagYAMLPath := filepath.Join(cfgDir, "sag.yaml")

	const group = "dxac66-grp"
	const item = "sag-test-dxac66-grp"
	const oldName = "upd66"
	const newName = "upd66-renamed"

	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, n := range []string{oldName, newName} {
			if resourceInSAGYAML(t, sagYAMLPath, n) {
				deleteViaStartTTY(t, cleanCtx, n)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		removeStorageGroup(t, sagYAMLPath, group)
		_, _ = r.Output(cleanCtx, "podman", "secret", "rm", item)
	})

	addStorageGroup(t, sagYAMLPath, group, storageGroup{backend: "podman", item: item, writable: true})
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC66: wait idle after group add: %v", err)
	}

	port, err := canaryPGPort(ctx, r)
	if err != nil {
		t.Fatalf("DXAC66: canaryPGPort: %v", err)
	}
	canary := dxh.ActiveCanaryParts
	dsn := "postgres://" + canary.User + ":" + canary.Password + "@host.containers.internal:" + port + "/" + canary.Database

	code, out := runSAG(t, ctx, []byte(dsn),
		"credential", "create", oldName,
		"--kind", "postgres",
		"--agent", "pi",
		"--group", group,
		"--tls", "disable",
		"--stdin",
	)
	if code != 0 {
		t.Fatalf("DXAC66: create grouped exit %d; output: %s", code, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC66: wait idle after create: %v", err)
	}

	code, tty := renameViaStartTTY(t, ctx, oldName, newName)
	if code != 0 {
		t.Fatalf("DXAC66: rename exit %d; want 0; output: %s", code, tty.RawOutput())
	}

	groupContent := readGroupItem(ctx, t, r, item)
	if _, ok := groupContent[newName+".conn"]; !ok {
		t.Fatalf("DXAC66: group item missing %s.conn; keys: %v", newName, sortedKeys(groupContent))
	}
	if _, ok := groupContent[oldName+".conn"]; ok {
		t.Fatalf("DXAC66: group item still has %s.conn after rename", oldName)
	}

	if secretExists(ctx, t, dxh.SuiteNames().ResConnSecret(newName)) {
		t.Fatalf("DXAC66: dedicated connection secret exists for grouped resource")
	}

	inspectOut, _, inspectErr := runSAGSeparate(t, ctx, "credential", "inspect", newName)
	if inspectErr != nil {
		t.Fatalf("DXAC66: inspect new name: %v", inspectErr)
	}
	if !strings.Contains(inspectOut, newName+".conn") {
		t.Fatalf("DXAC66: inspect output missing grouped ref; got: %s", inspectOut)
	}

	t.Run("read_only_group", func(t *testing.T) {
		const roGroup = "dxac66-ro"
		const roItem = "sag-test-dxac66-ro"
		const roOld = "upd66ro"

		t.Cleanup(func() {
			cleanCtx := context.Background()
			if resourceInSAGYAML(t, sagYAMLPath, roOld) {
				deleteViaStartTTY(t, cleanCtx, roOld)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
			removeStorageGroup(t, sagYAMLPath, roGroup)
			_, _ = r.Output(cleanCtx, "podman", "secret", "rm", roItem)
		})

		addStorageGroup(t, sagYAMLPath, roGroup, storageGroup{backend: "podman", item: roItem, writable: false})
		if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
			t.Fatalf("DXAC66-ro: wait idle after ro group add: %v", err)
		}

		_, _ = r.Output(ctx, "podman", "secret", "rm", roItem)
		roBlob, err := json.Marshal(map[string]string{roOld + ".conn": dsn})
		if err != nil {
			t.Fatal(err)
		}
		roCmd := exec.CommandContext(ctx, "podman", "secret", "create", "--label", "sag.group="+roGroup, roItem, "-")
		roCmd.Stdin = bytes.NewReader(roBlob)
		if out, err := roCmd.CombinedOutput(); err != nil {
			t.Fatalf("DXAC66-ro: create ro item secret: %v; output: %s", err, out)
		}
		if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
			t.Fatalf("DXAC66-ro: wait idle: %v", err)
		}

		code, out := runSAG(t, ctx, nil,
			"credential", "create", roOld,
			"--kind", "postgres",
			"--group", roGroup,
			"--existing-key", roOld+".conn",
			"--agent", "pi",
			"--tls", "disable",
			"--accept-failed-check",
		)
		if code != 0 {
			t.Fatalf("DXAC66-ro: create exit %d; output: %s", code, out)
		}
		if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
			t.Fatalf("DXAC66-ro: wait idle after create: %v", err)
		}

		code, combined := runSAGSetsid(t, ctx, nil,
			"credential", "update", roOld, "--rename", roOld+"-new",
		)
		if code != 1 {
			t.Fatalf("DXAC66-ro: rename ro group: exit %d; want 1; output: %s", code, combined)
		}
		if !strings.Contains(combined, "read-only") {
			t.Fatalf("DXAC66-ro: output %q missing read-only message", combined)
		}
	})
}

func DXAC67_UpdateRenameRollbackAfterServiceStart(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC67: wait idle: %v", err)
	}

	const name = "upd67"
	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	makeUpdateResource(t, ctx, name)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		if resourceInSAGYAML(t, sagYAMLPath, name) {
			deleteViaStartTTY(t, cleanCtx, name)
		}
		for _, sn := range []string{dxh.SuiteNames().ResConnSecret(name), dxh.SuiteNames().ResConnSecret(name + "-r67")} {
			if secretExists(cleanCtx, t, sn) {
				_, _ = r.Output(cleanCtx, "podman", "secret", "rm", sn)
			}
		}
	})

	before := yamlSHA(t, home)
	oldConn := dxh.SuiteNames().ResConnSecret(name)

	t.Setenv("SAG_TEST_FAIL_CRED_UPDATE_SERVICE_START", "1")
	code, tty67 := renameViaStartTTY(t, ctx, name, name+"-r67")
	if code != 1 {
		t.Fatalf("DXAC67: hook rollback: exit %d; want 1; output: %s", code, tty67.RawOutput())
	}

	after := yamlSHA(t, home)
	if before != after {
		t.Fatalf("DXAC67: sag.yaml SHA mismatch after rollback")
	}

	if !secretExists(ctx, t, oldConn) {
		t.Fatalf("DXAC67: old secret %s missing after rollback", oldConn)
	}
	if secretExists(ctx, t, dxh.SuiteNames().ResConnSecret(name+"-r67")) {
		t.Fatalf("DXAC67: new secret still exists after rollback")
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC67: wait idle after rollback: %v", err)
	}

	caPath := filepath.Join(dxh.CfgDir(home), "ca.pem")
	if err := healthzOK(ctx, caPath); err != nil {
		t.Fatalf("DXAC67: /healthz after rollback: %v", err)
	}
}

func DXAC68_UpdateRenameDeleteOldFails(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC68: wait idle: %v", err)
	}

	const name = "upd68"
	const newName = "upd68-renamed"
	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	makeUpdateResource(t, ctx, name)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, n := range []string{name, newName} {
			if resourceInSAGYAML(t, sagYAMLPath, n) {
				deleteViaStartTTY(t, cleanCtx, n)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		for _, sn := range []string{dxh.SuiteNames().ResConnSecret(name), dxh.SuiteNames().ResConnSecret(newName)} {
			if secretExists(cleanCtx, t, sn) {
				_, _ = r.Output(cleanCtx, "podman", "secret", "rm", sn)
			}
		}
	})

	oldConn := dxh.SuiteNames().ResConnSecret(name)

	code, combined := renameWithEnv(t, ctx, name, newName,
		[]string{"SAG_TEST_FAIL_CRED_UPDATE_DELETE_OLD=1"},
	)
	if code != 0 {
		t.Fatalf("DXAC68: exit %d; want 0; output: %s", code, combined)
	}
	if !strings.Contains(combined, "warn") {
		t.Fatalf("DXAC68: output missing warn line; got: %s", combined)
	}
	if !strings.Contains(combined, oldConn) {
		t.Fatalf("DXAC68: warn line missing old secret name %q; got: %s", oldConn, combined)
	}

	if !secretExists(ctx, t, oldConn) {
		t.Fatalf("DXAC68: old secret %s absent after delete-fail hook", oldConn)
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC68: wait idle: %v", err)
	}
}

func renameWithEnv(t *testing.T, ctx context.Context, name, newName string, extraEnv []string) (int, string) {
	t.Helper()
	for _, kv := range extraEnv {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) == 2 {
			t.Setenv(parts[0], parts[1])
		}
	}
	code, tty := renameViaStartTTY(t, ctx, name, newName)
	return code, tty.RawOutput()
}

func DXAC69_UpdateRenameAdoptsUnowned(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC69: wait idle: %v", err)
	}

	const name = "upd69"
	const newName = "upd69-renamed"
	extraSecret := dxh.SuiteNames().Name + "-res-" + name + ".extra"

	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	makeUpdateResource(t, ctx, name)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, n := range []string{name, newName} {
			if resourceInSAGYAML(t, sagYAMLPath, n) {
				deleteViaStartTTY(t, cleanCtx, n)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		for _, sn := range []string{
			dxh.SuiteNames().ResConnSecret(name),
			dxh.SuiteNames().ResConnSecret(newName),
			extraSecret,
			dxh.SuiteNames().Name + "-res-" + newName + ".extra",
		} {
			if secretExists(cleanCtx, t, sn) {
				_, _ = r.Output(cleanCtx, "podman", "secret", "rm", sn)
			}
		}
	})

	cmd := exec.CommandContext(ctx, "podman", "secret", "create",
		"--label", "sag.resource="+name,
		"--label", "sag.kind=postgres",
		"--label", "sag.role=extra",
		"--label", "sag.instance="+dxh.SuiteNames().Name,
		extraSecret, "-",
	)
	cmd.Stdin = strings.NewReader("extra-value")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("DXAC69: create extra secret: %v; output: %s", err, out)
	}

	code, tty := renameViaStartTTY(t, ctx, name, newName)
	if code != 0 {
		t.Fatalf("DXAC69: rename exit %d; want 0; output: %s", code, tty.RawOutput())
	}

	out := tty.RawOutput()
	if !strings.Contains(out, "warn secret "+extraSecret+" is not owned") {
		t.Fatalf("DXAC69: output missing unowned warn; got: %s", out)
	}

	if !secretExists(ctx, t, extraSecret) {
		t.Fatalf("DXAC69: unowned original %s absent", extraSecret)
	}
	if !secretExists(ctx, t, dxh.SuiteNames().Name+"-res-"+newName+".extra") {
		t.Fatalf("DXAC69: adopted secret %s absent", extraSecret)
	}

	inspectOut, _, inspectErr := runSAGSeparate(t, ctx, "credential", "inspect", newName)
	if inspectErr != nil {
		t.Fatalf("DXAC69: inspect %s: %v", newName, inspectErr)
	}
	if !strings.Contains(inspectOut, newName+".extra") {
		t.Fatalf("DXAC69: inspect missing adopted secret; got: %s", inspectOut)
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC69: wait idle: %v", err)
	}
}

func DXAC70_UpdateRenameAWS(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureBootstrapped(t)
	dxh.EnsureCanary(t)
	dxh.EnsureLocalStack(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC70: wait idle: %v", err)
	}

	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	const name = "upd70"
	const newName = "upd70-renamed"
	const awsConn = "sag/upd70/conn"
	const awsNewConn = "sag/upd70-renamed/conn"

	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, n := range []string{name, newName} {
			if resourceInSAGYAML(t, sagYAMLPath, n) {
				deleteViaStartTTY(t, cleanCtx, n)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		for _, sn := range []string{awsConn, awsNewConn} {
			if exists, _ := dxh.LocalStackSecretExists(cleanCtx, sn); exists {
				_ = dxh.LocalStackDeleteSecret(cleanCtx, sn)
			}
		}
	})

	port, err := canaryPGPort(ctx, r)
	if err != nil {
		t.Fatalf("DXAC70: get canary PG port: %v", err)
	}
	canary := dxh.ActiveCanaryParts
	dsn := (&url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(canary.User, canary.Password),
		Host:   "host.containers.internal:" + port,
		Path:   "/" + canary.Database,
	}).String()

	code, out := runSAG(t, ctx, []byte(dsn),
		"credential", "create", name,
		"--kind", "postgres",
		"--agent", "pi",
		"--backend", "aws-sm",
		"--tls", "disable",
		"--stdin",
		"--accept-failed-check",
	)
	if code != 0 {
		t.Fatalf("DXAC70: create aws exit %d; output: %s", code, out)
	}
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC70: wait idle after create: %v", err)
	}

	code, tty := renameViaStartTTY(t, ctx, name, newName)
	if code != 0 {
		t.Fatalf("DXAC70: rename exit %d; want 0; output: %s", code, tty.RawOutput())
	}

	newExists, err := dxh.LocalStackSecretExists(ctx, awsNewConn)
	if err != nil {
		t.Fatalf("DXAC70: check new secret: %v", err)
	}
	if !newExists {
		t.Fatalf("DXAC70: new AWS secret %s absent", awsNewConn)
	}

	oldExists, err := dxh.LocalStackSecretExists(ctx, awsConn)
	if err != nil {
		t.Fatalf("DXAC70: check old secret: %v", err)
	}
	if oldExists {
		t.Fatalf("DXAC70: old AWS secret %s still exists", awsConn)
	}

	tags, err := dxh.LocalStackTags(ctx, awsNewConn)
	if err != nil {
		t.Fatalf("DXAC70: get tags for %s: %v", awsNewConn, err)
	}
	wantTags := map[string]string{
		"sag.resource": newName,
		"sag.kind":     "postgres",
		"sag.role":     "connection",
		"sag.instance": dxh.SuiteNames().Container(),
	}
	if !maps.Equal(tags, wantTags) {
		t.Fatalf("DXAC70: tags of %s = %v; want exactly %v", awsNewConn, tags, wantTags)
	}

	copyCode, _ := runSAG(t, ctx, nil, "credential", "copy-aws", "whatever", "whatever-new")
	if copyCode != 2 {
		t.Fatalf("DXAC70: sag credential copy-aws on host: exit %d; want 2", copyCode)
	}
	catCode, _ := runSAG(t, ctx, nil, "secret", "cat", "whatever")
	if catCode != 2 {
		t.Fatalf("DXAC70: sag secret cat on host: exit %d; want 2", catCode)
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC70: wait idle after rename: %v", err)
	}
}

func DXAC71_UpdateRenameWithFlags(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC71: wait idle: %v", err)
	}

	const name = "upd71"
	const newName = "upd71-renamed"
	home := os.Getenv("HOME")
	sagYAMLPath := filepath.Join(dxh.CfgDir(home), "sag.yaml")

	makeUpdateResource(t, ctx, name)
	t.Cleanup(func() {
		cleanCtx := context.Background()
		for _, n := range []string{name, newName} {
			if resourceInSAGYAML(t, sagYAMLPath, n) {
				deleteViaStartTTY(t, cleanCtx, n)
				_ = dxh.WaitLaunchAgentIdle(cleanCtx, r, uid)
			}
		}
		for _, sn := range []string{dxh.SuiteNames().ResConnSecret(name), dxh.SuiteNames().ResConnSecret(newName)} {
			if secretExists(cleanCtx, t, sn) {
				_, _ = r.Output(cleanCtx, "podman", "secret", "rm", sn)
			}
		}
	})

	configCheckFile := filepath.Join(t.TempDir(), "configcheck")
	t.Setenv("SAG_TEST_CRED_UPDATE_CONFIG_CHECK_FILE", configCheckFile)

	code, tty := renameViaStartTTY(t, ctx, name, newName,
		"--description", "dxac71-desc",
		"--agent", "other-sub",
	)
	if code != 0 {
		t.Fatalf("DXAC71: rename with flags exit %d; want 0; output: %s", code, tty.RawOutput())
	}

	out := tty.RawOutput()
	okCount := strings.Count(out, "ok sag.yaml")
	if okCount != 1 {
		t.Fatalf("DXAC71: 'ok sag.yaml' appeared %d times; want 1 (single write)", okCount)
	}

	ccData, ccErr := os.ReadFile(configCheckFile)
	if ccErr != nil {
		t.Fatalf("DXAC71: read config check file: %v", ccErr)
	}
	ccCount := 0
	for _, line := range strings.Split(strings.TrimSpace(string(ccData)), "\n") {
		if strings.TrimSpace(line) != "" {
			ccCount++
		}
	}
	if ccCount != 1 {
		t.Fatalf("DXAC71: config check invoked %d times; want 1", ccCount)
	}

	result := inspectJSON(t, ctx, newName)
	if desc, _ := result["description"].(string); desc != "dxac71-desc" {
		t.Fatalf("DXAC71: description = %q; want %q", desc, "dxac71-desc")
	}
	agents, _ := result["agents"].([]any)
	if len(agents) != 1 || agents[0] != "other-sub" {
		t.Fatalf("DXAC71: agents = %v; want [other-sub]", agents)
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC71: wait idle: %v", err)
	}
}

func DXAC72_UpdateNoValueLeak(t *testing.T, ctx context.Context) {
	t.Helper()
	dxh.EnsureCanary(t)

	uid := fmt.Sprintf("%d", os.Getuid())
	r := dxh.NewRunner()
	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC72: wait idle: %v", err)
	}

	canary := dxh.ActiveCanaryParts
	namedParts := map[string]string{
		"password": canary.Password,
		"host":     canary.Host,
		"user":     canary.User,
		"database": canary.Database,
	}

	stdout, stderr, shimDir72, runErr := runSAGSeparateRecorded(t, ctx, "credential", "update", "canary", "--description", "ac72-check")
	if runErr != nil {
		t.Fatalf("DXAC72: update: %v\nstdout: %s\nstderr: %s", runErr, redactParts(stdout, namedParts), redactParts(stderr, namedParts))
	}
	combined := stdout + stderr

	namedSources := map[string]string{
		"update stdout": stdout,
		"update stderr": stderr,
	}

	daemonLogs, err := r.Output(ctx, "podman", "logs", dxh.SuiteNames().Container())
	if err != nil {
		t.Fatalf("DXAC72: podman logs %s: %v", dxh.SuiteNames().Container(), err)
	}
	namedSources["daemon log"] = string(daemonLogs)

	findings := dxh.SearchNamedParts(namedSources, namedParts)
	if len(findings) > 0 {
		t.Fatalf("DXAC72: credential parts found in sources: %v", findings)
	}

	if strings.Contains(combined, "--showsecret") {
		t.Fatalf("DXAC72: output contains --showsecret")
	}
	if strings.Contains(string(daemonLogs), "--showsecret") {
		t.Fatalf("DXAC72: daemon log contains --showsecret")
	}

	podmanRecs72 := readPodmanRecords(t, shimDir72)
	if len(podmanRecs72) == 0 {
		t.Fatalf("DXAC72: no podman records found; shim must have been called at least once")
	}
	credParts := []string{canary.Password, canary.Host, canary.User, canary.Database}
	for i, rec := range podmanRecs72 {
		for _, arg := range rec.Argv {
			if arg == "--showsecret" {
				t.Fatalf("DXAC72: record %d argv contains --showsecret", i)
			}
		}
		for _, part := range credParts {
			if part == "" {
				continue
			}
			for _, arg := range rec.Argv {
				if strings.Contains(arg, part) {
					t.Fatalf("DXAC72: record %d argv contains credential part", i)
				}
			}
			for k, v := range rec.Env {
				if strings.Contains(v, part) && k != "HOME" {
					t.Fatalf("DXAC72: record %d env contains credential part", i)
				}
			}
		}
	}

	if err := dxh.WaitLaunchAgentIdle(ctx, r, uid); err != nil {
		t.Fatalf("DXAC72: wait idle: %v", err)
	}
}

func redactParts(text string, parts map[string]string) string {
	for _, v := range parts {
		if v != "" {
			text = strings.ReplaceAll(text, v, "<redacted>")
		}
	}
	return text
}
