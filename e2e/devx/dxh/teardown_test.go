package dxh_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func newCleanTeardownFake(home, uid, cfgDir string) (*fakeRunner, dxh.TeardownConfig) {
	r := newFake()
	r.set("podman secret ls --format {{.Name}}", nil, nil)
	r.set("podman ps -a --filter label=sag.devx-e2e=1 --format {{.Names}}", nil, nil)
	r.set("podman volume ls --filter label=sag.devx-e2e=1 --format {{.Name}}", nil, nil)
	r.set("podman network ls --filter label=sag.devx-e2e=1 --format {{.Name}}", nil, nil)
	r.set("podman image ls --filter label=sag.devx-e2e=1 --format {{.Repository}}:{{.Tag}}", nil, nil)
	if runtime.GOOS == "linux" {
		r.set("systemctl --user show -p LoadState --value sag.service", []byte("active\n"), nil)
		r.set("systemctl --user stop sag", nil, nil)
		r.set("rm -f "+home+"/.config/containers/systemd/sag.container", nil, nil)
		r.set("systemctl --user daemon-reload", nil, nil)
	} else {
		r.set("launchctl print gui/"+uid+"/net.kanthorlabs.sag", nil, nil)
		r.set("launchctl bootout gui/"+uid+"/net.kanthorlabs.sag", nil, nil)
		r.set("rm -f "+home+"/Library/LaunchAgents/net.kanthorlabs.sag.plist", nil, nil)
		r.set("rm -rf "+home+"/Library/Logs/sag", nil, nil)
	}
	r.set("podman rm -f sag", nil, nil)
	r.set("podman volume ls --filter name=^sag-state$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-master-key$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-tls-cert$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-tls-key$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-aws-credentials$ --format {{.Name}}", nil, nil)
	if cfgDir != "" {
		r.set("rm -rf "+cfgDir, nil, nil)
	}
	cfg := dxh.TeardownConfig{Home: home, UID: uid, CfgDir: cfgDir}
	return r, cfg
}

func TestTeardownOrder(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	shared := [][]string{
		{"podman", "secret", "ls", "--format", "{{.Name}}"},
		{"podman", "secret", "ls", "--format", "{{.Name}}"},
		{"podman", "ps", "-a", "--filter", "label=sag.devx-e2e=1", "--format", "{{.Names}}"},
		{"podman", "volume", "ls", "--filter", "label=sag.devx-e2e=1", "--format", "{{.Name}}"},
		{"podman", "secret", "ls", "--format", "{{.Name}}"},
		{"podman", "network", "ls", "--filter", "label=sag.devx-e2e=1", "--format", "{{.Name}}"},
		{"podman", "image", "ls", "--filter", "label=sag.devx-e2e=1", "--format", "{{.Repository}}:{{.Tag}}"},
	}
	var platform [][]string
	if runtime.GOOS == "linux" {
		platform = [][]string{
			{"systemctl", "--user", "show", "-p", "LoadState", "--value", "sag.service"},
			{"systemctl", "--user", "stop", "sag"},
			{"rm", "-f", "/home/u/.config/containers/systemd/sag.container"},
			{"systemctl", "--user", "daemon-reload"},
		}
	} else {
		platform = [][]string{
			{"launchctl", "print", "gui/1000/net.kanthorlabs.sag"},
			{"launchctl", "bootout", "gui/1000/net.kanthorlabs.sag"},
			{"rm", "-f", "/home/u/Library/LaunchAgents/net.kanthorlabs.sag.plist"},
			{"rm", "-rf", "/home/u/Library/Logs/sag"},
		}
	}
	tail := [][]string{
		{"podman", "rm", "-f", "sag"},
		{"podman", "volume", "ls", "--filter", "name=^sag-state$", "--format", "{{.Name}}"},
		{"podman", "secret", "ls", "--filter", "name=^sag-master-key$", "--format", "{{.Name}}"},
		{"podman", "secret", "ls", "--filter", "name=^sag-tls-cert$", "--format", "{{.Name}}"},
		{"podman", "secret", "ls", "--filter", "name=^sag-tls-key$", "--format", "{{.Name}}"},
		{"podman", "secret", "ls", "--filter", "name=^sag-aws-credentials$", "--format", "{{.Name}}"},
		{"rm", "-rf", "/home/u/.config/sag"},
	}
	want := append(append(shared, platform...), tail...)
	if len(r.calls) != len(want) {
		t.Fatalf("got %d calls, want %d:\n%v", len(r.calls), len(want), r.calls)
	}
	for i, w := range want {
		if !slices.Equal(r.calls[i], w) {
			t.Errorf("call[%d] = %v, want %v", i, r.calls[i], w)
		}
	}
}

func TestTeardownRemovesOnlyLabeled(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman ps -a --filter label=sag.devx-e2e=1 --format {{.Names}}", []byte("test-container\n"), nil)
	r.set("podman rm -f --volumes test-container", nil, nil)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	removed := callsContaining(r.calls, "podman rm")
	for _, call := range removed {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "foreign-app") || strings.Contains(joined, "foreign-db") || strings.Contains(joined, "foreign-cache") {
			t.Errorf("teardown removed non-SAG object: %v", call)
		}
	}
}

func TestTeardownNeverCallsResourceDelete(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman secret ls --format {{.Name}}", []byte("sag-res-canary.conn\n"), nil)
	r.set(`podman secret inspect sag-res-canary.conn --format {{index .Spec.Labels "sag.resource"}}`, []byte("true"), nil)
	r.set("podman secret rm sag-res-canary.conn", nil, nil)
	r.set(`podman secret inspect sag-res-canary.conn --format {{index .Spec.Labels "sag.group"}}`, nil, nil)
	r.set(`podman secret inspect sag-res-canary.conn --format {{index .Spec.Labels "sag.devx-e2e"}}`, nil, nil)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	for _, call := range r.calls {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "resource") && strings.Contains(joined, "delete") {
			t.Errorf("teardown called resource delete: %v", call)
		}
		if strings.Contains(joined, "dependency") && strings.Contains(joined, "delete") {
			t.Errorf("teardown called dependency delete: %v", call)
		}
	}
}

func TestTeardownKeepsCanonicalImages(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	for _, call := range r.calls {
		if slices.Contains(call, "rmi") && slices.ContainsFunc(call, func(s string) bool {
			return strings.HasPrefix(s, "docker.io/kanthorlabs/sag:")
		}) {
			t.Errorf("teardown removed canonical image: %v", call)
		}
	}
}

func TestTeardownKeepsCanonicalImagesWhenLabeled(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman image ls --filter label=sag.devx-e2e=1 --format {{.Repository}}:{{.Tag}}", []byte(dxh.TestImage+"\ndocker.io/kanthorlabs/sag:main\n"), nil)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	for _, call := range r.calls {
		joined := strings.Join(call, " ")
		if slices.Contains(call, "rmi") && slices.Contains(call, dxh.TestImage) {
			t.Errorf("teardown removed the test image: %v", call)
		}
		if strings.HasPrefix(joined, "podman rmi") && strings.Contains(joined, "docker.io/kanthorlabs/sag") {
			t.Errorf("teardown removed or tagged canonical image: %v", call)
		}
		if strings.HasPrefix(joined, "podman tag") && strings.Contains(joined, "docker.io/kanthorlabs/sag") {
			t.Errorf("teardown called podman tag with canonical image: %v", call)
		}
	}
}

func TestTeardownCleanMachineIsNil(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatalf("expected nil on clean machine: %v", err)
	}
}

func TestTeardownLinuxSkipsStopWhenUnitAbsent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	r := newFake()
	r.set("podman secret ls --format {{.Name}}", nil, nil)
	r.set("podman ps -a --filter label=sag.devx-e2e=1 --format {{.Names}}", nil, nil)
	r.set("podman volume ls --filter label=sag.devx-e2e=1 --format {{.Name}}", nil, nil)
	r.set("podman network ls --filter label=sag.devx-e2e=1 --format {{.Name}}", nil, nil)
	r.set("systemctl --user show -p LoadState --value sag.service", []byte("not-found\n"), nil)
	r.set("rm -f /home/u/.config/containers/systemd/sag.container", nil, nil)
	r.set("systemctl --user daemon-reload", nil, nil)
	r.set("podman rm -f sag", nil, nil)
	r.set("podman volume ls --filter name=^sag-state$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-master-key$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-tls-cert$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-tls-key$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-aws-credentials$ --format {{.Name}}", nil, nil)
	r.set("podman image ls --filter label=sag.devx-e2e=1 --format {{.Repository}}:{{.Tag}}", nil, nil)
	cfg := dxh.TeardownConfig{Home: "/home/u", UID: "1000"}

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatalf("Teardown on clean machine: %v", err)
	}
	for _, call := range r.calls {
		if strings.Join(call, " ") == "systemctl --user stop sag" {
			t.Fatal("Teardown called systemctl stop when unit was not-found")
		}
	}
}

func TestTeardownBootoutTarget(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	for _, call := range r.calls {
		if len(call) > 0 && call[0] == "launchctl" {
			if len(call) != 3 {
				t.Errorf("bootout call has %d args, want 3: %v", len(call), call)
				continue
			}
			want := "gui/1000/net.kanthorlabs.sag"
			if call[2] != want {
				t.Errorf("bootout target = %q, want %q", call[2], want)
			}
		}
	}
}

func TestTeardownSkipsBootoutWhenAgentAbsent(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("launchctl print gui/1000/net.kanthorlabs.sag", nil, fmt.Errorf("exit status 113"))
	r.set("launchctl bootout gui/1000/net.kanthorlabs.sag", nil, fmt.Errorf("exit status 3"))

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}
	if got := callsContaining(r.calls, "launchctl bootout"); len(got) != 0 {
		t.Errorf("bootout called for absent agent: %v", got)
	}
}

func TestTeardownRemovesFiles(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman volume ls --filter name=^sag-state$ --format {{.Name}}", []byte("sag-state\n"), nil)
	r.set("podman volume rm sag-state", nil, nil)
	r.set("podman secret ls --filter name=^sag-aws-credentials$ --format {{.Name}}", []byte("sag-aws-credentials\n"), nil)
	r.set("podman secret rm sag-aws-credentials", nil, nil)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	var wantSubstrings []string
	if runtime.GOOS == "linux" {
		wantSubstrings = []string{
			"/home/u/.config/containers/systemd/sag.container",
			"/home/u/.config/sag",
			"sag-aws-credentials",
		}
	} else {
		wantSubstrings = []string{
			"/home/u/Library/LaunchAgents/net.kanthorlabs.sag.plist",
			"/home/u/Library/Logs/sag",
			"/home/u/.config/sag",
			"sag-aws-credentials",
		}
	}
	joined := func() string {
		var parts []string
		for _, call := range r.calls {
			parts = append(parts, strings.Join(call, " "))
		}
		return strings.Join(parts, "\n")
	}()
	for _, want := range wantSubstrings {
		if !strings.Contains(joined, want) {
			t.Errorf("teardown did not act on %q", want)
		}
	}
}

func TestTeardownRunsEachStepAfterAFailure(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman rm -f sag", nil, fmt.Errorf("podman rm failed"))

	err := dxh.Teardown(context.Background(), r, cfg)
	if err == nil {
		t.Fatal("expected error when a step fails")
	}

	subsequentCalls := []string{
		"podman volume ls --filter name=^sag-state$ --format {{.Name}}",
		"podman secret ls --filter name=^sag-master-key$ --format {{.Name}}",
		"rm -rf /home/u/.config/sag",
	}
	for _, want := range subsequentCalls {
		if firstIndexContaining(r.calls, want) < 0 {
			t.Errorf("teardown did not run step %q after prior failure", want)
		}
	}
}

func TestTeardownSecretInspectBeforeRm(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman secret ls --format {{.Name}}", []byte("sag-res-canary.conn\n"), nil)
	r.set(`podman secret inspect sag-res-canary.conn --format {{index .Spec.Labels "sag.resource"}}`, []byte("true"), nil)
	r.set("podman secret rm sag-res-canary.conn", nil, nil)
	r.set(`podman secret inspect sag-res-canary.conn --format {{index .Spec.Labels "sag.group"}}`, nil, nil)
	r.set(`podman secret inspect sag-res-canary.conn --format {{index .Spec.Labels "sag.devx-e2e"}}`, nil, nil)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	inspectIdx := firstIndexContaining(r.calls, `inspect sag-res-canary.conn --format`)
	rmIdx := firstIndexContaining(r.calls, "secret rm sag-res-canary.conn")
	if inspectIdx < 0 {
		t.Fatal("no secret inspect call found")
	}
	if rmIdx < 0 {
		t.Fatal("no secret rm call found")
	}
	if inspectIdx >= rmIdx {
		t.Errorf("inspect (call[%d]) must come before rm (call[%d])", inspectIdx, rmIdx)
	}
}

func TestTeardownDevxE2ELabeledSecret(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman secret ls --format {{.Name}}", []byte("test-secret\n"), nil)
	r.set(`podman secret inspect test-secret --format {{index .Spec.Labels "sag.resource"}}`, nil, nil)
	r.set(`podman secret inspect test-secret --format {{index .Spec.Labels "sag.group"}}`, nil, nil)
	r.set(`podman secret inspect test-secret --format {{index .Spec.Labels "sag.devx-e2e"}}`, []byte("1"), nil)
	r.set("podman secret rm test-secret", nil, nil)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	rmFound := false
	for _, call := range r.calls {
		if slices.Contains(call, "secret") && slices.Contains(call, "rm") && slices.Contains(call, "test-secret") {
			rmFound = true
		}
	}
	if !rmFound {
		t.Error("teardown did not remove sag.devx-e2e labeled secret")
	}
}

func TestTeardownSkipsUnlabeledSecret(t *testing.T) {
	r, cfg := newCleanTeardownFake("/home/u", "1000", "/home/u/.config/sag")
	r.set("podman secret ls --format {{.Name}}", []byte("unrelated-secret\n"), nil)
	r.set(`podman secret inspect unrelated-secret --format {{index .Spec.Labels "sag.resource"}}`, nil, nil)
	r.set(`podman secret inspect unrelated-secret --format {{index .Spec.Labels "sag.group"}}`, nil, nil)
	r.set(`podman secret inspect unrelated-secret --format {{index .Spec.Labels "sag.devx-e2e"}}`, nil, nil)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	for _, call := range r.calls {
		if slices.Contains(call, "secret") && slices.Contains(call, "rm") && slices.Contains(call, "unrelated-secret") {
			t.Errorf("teardown removed unlabeled secret: %v", call)
		}
	}
}

func TestTeardownRestoresSuiteConfig(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	inst := instance.Names{Name: "sag-e2e", Port: 9999}
	r, cfg := newCleanTeardownFakeE2E("/home/u", "1000", cfgDir)
	cfg.Names = inst

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatalf("Teardown: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(cfgDir, "sag.yaml"))
	if err != nil {
		t.Fatalf("sag.yaml not restored after teardown: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "sag-e2e") {
		t.Errorf("restored sag.yaml has no instance name sag-e2e:\n%s", content)
	}
	if !strings.Contains(content, "9999") {
		t.Errorf("restored sag.yaml has no port 9999:\n%s", content)
	}
}

func firstIndexContaining(calls [][]string, text string) int {
	for i, call := range calls {
		if strings.Contains(strings.Join(call, " "), text) {
			return i
		}
	}
	return -1
}

func callsContaining(calls [][]string, text string) [][]string {
	var out [][]string
	for _, call := range calls {
		if strings.Contains(strings.Join(call, " "), text) {
			out = append(out, call)
		}
	}
	return out
}

func TestTeardownRefusesUnsafePaths(t *testing.T) {
	cases := []dxh.TeardownConfig{
		{Home: "", UID: "1000"},
		{Home: "/", UID: "1000"},
		{Home: "relative/home", UID: "1000"},
		{Home: "/home/u", UID: "1000", CfgDir: "/home/u"},
		{Home: "/home/u", UID: "1000", CfgDir: "relative/sag"},
	}
	for _, cfg := range cases {
		r := newFake()
		if err := dxh.Teardown(context.Background(), r, cfg); err == nil {
			t.Errorf("Teardown(%+v) = nil, want refusal", cfg)
		}
		if len(r.calls) != 0 {
			t.Errorf("Teardown(%+v) ran %v, want no call", cfg, r.calls)
		}
	}
}

func TestTeardownLinuxNoMachineSync(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux teardown")
	}
	cfgDir := filepath.Join(t.TempDir(), "sag")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	r, cfg := newCleanTeardownFake("/home/u", "1000", cfgDir)
	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatalf("Teardown with an existing cfg dir on Linux: %v", err)
	}
	for _, c := range r.calls {
		if strings.HasPrefix(strings.Join(c, " "), "podman machine") {
			t.Errorf("Linux teardown called %q", c)
		}
	}
}

func newCleanTeardownFakeE2E(home, uid, cfgDir string) (*fakeRunner, dxh.TeardownConfig) {
	names := instance.Names{Name: "sag-e2e", Port: 19443}
	r := newFake()
	r.set("podman secret ls --format {{.Name}}", nil, nil)
	r.set("podman ps -a --filter label=sag.devx-e2e=1 --format {{.Names}}", nil, nil)
	r.set("podman volume ls --filter label=sag.devx-e2e=1 --format {{.Name}}", nil, nil)
	r.set("podman network ls --filter label=sag.devx-e2e=1 --format {{.Name}}", nil, nil)
	r.set("podman image ls --filter label=sag.devx-e2e=1 --format {{.Repository}}:{{.Tag}}", nil, nil)
	if runtime.GOOS == "linux" {
		r.set("systemctl --user show -p LoadState --value sag-e2e.service", []byte("active\n"), nil)
		r.set("systemctl --user stop sag-e2e", nil, nil)
		r.set("rm -f "+home+"/.config/containers/systemd/sag-e2e.container", nil, nil)
		r.set("systemctl --user daemon-reload", nil, nil)
	} else {
		r.set("launchctl print gui/"+uid+"/net.kanthorlabs.sag-e2e", nil, nil)
		r.set("launchctl bootout gui/"+uid+"/net.kanthorlabs.sag-e2e", nil, nil)
		r.set("rm -f "+home+"/Library/LaunchAgents/net.kanthorlabs.sag-e2e.plist", nil, nil)
		r.set("rm -rf "+home+"/Library/Logs/sag-e2e", nil, nil)
	}
	r.set("podman rm -f sag-e2e", nil, nil)
	r.set("podman volume ls --filter name=^sag-e2e-state$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-e2e-master-key$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-e2e-tls-cert$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-e2e-tls-key$ --format {{.Name}}", nil, nil)
	r.set("podman secret ls --filter name=^sag-e2e-aws-credentials$ --format {{.Name}}", nil, nil)
	if cfgDir != "" {
		r.set("rm -rf "+cfgDir, nil, nil)
	}
	cfg := dxh.TeardownConfig{Home: home, UID: uid, CfgDir: cfgDir, Names: names}
	return r, cfg
}

func TestTeardownWithNonDefaultNamesUsesE2ETargets(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	r, cfg := newCleanTeardownFakeE2E("/home/u", "1000", cfgDir)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	rmFound := false
	volFound := false
	for _, call := range r.calls {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "rm -f sag-e2e") {
			rmFound = true
		}
		if strings.Contains(joined, "sag-e2e-state") {
			volFound = true
		}
	}
	if !rmFound {
		t.Error("teardown did not remove sag-e2e container")
	}
	if !volFound {
		t.Error("teardown did not reference sag-e2e-state volume")
	}
}

func TestTeardownNonDefaultNamesNeverTouchesDefault(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "cfg")
	r, cfg := newCleanTeardownFakeE2E("/home/u", "1000", cfgDir)

	if err := dxh.Teardown(context.Background(), r, cfg); err != nil {
		t.Fatal(err)
	}

	for _, call := range r.calls {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "rm -f sag") && !strings.Contains(joined, "rm -f sag-") {
			t.Errorf("teardown removed default container: %v", call)
		}
		if strings.Contains(joined, "sag-state") {
			t.Errorf("teardown referenced default volume: %v", call)
		}
		for _, s := range []string{"sag-master-key", "sag-tls-cert", "sag-tls-key", "sag-aws-credentials"} {
			if strings.Contains(joined, s) {
				t.Errorf("teardown referenced default secret %q: %v", s, call)
			}
		}
		if strings.Contains(joined, "net.kanthorlabs.sag") && !strings.Contains(joined, "net.kanthorlabs.sag-") {
			t.Errorf("teardown referenced default LaunchAgent: %v", call)
		}
		if strings.Contains(joined, "sag.container") {
			t.Errorf("teardown referenced default Quadlet: %v", call)
		}
	}
}
