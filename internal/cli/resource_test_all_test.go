package cli

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/core"
)

func withMultipleResources(t *testing.T, resources map[string]*preflightAdapter) {
	t.Helper()
	names := make([]string, 0, len(resources))
	for n := range resources {
		names = append(names, n)
	}
	sort.Strings(names)

	savedNames := loadResourceNames
	savedLoad := loadResource
	t.Cleanup(func() {
		loadResourceNames = savedNames
		loadResource = savedLoad
	})

	loadResourceNames = func() ([]string, error) { return names, nil }
	loadResource = func(name string) (resourceTarget, error) {
		a, ok := resources[name]
		if !ok {
			return resourceTarget{}, errors.New("resource " + name + " is not in the config")
		}
		return resourceTarget{Adapter: a, Config: core.ResourceConfig{Name: name}}, nil
	}
}

func withZeroResources(t *testing.T) {
	t.Helper()
	saved := loadResourceNames
	t.Cleanup(func() { loadResourceNames = saved })
	loadResourceNames = func() ([]string, error) { return nil, nil }
}

func runResourceTestAll() (int, string, string) {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	std := IO{In: strings.NewReader(""), Out: out, Err: errOut, IsTerminal: func(any) bool { return false }, Mode: ModeContainer}
	code := Run([]string{"resource", "test", "--all"}, std)
	return code, out.String(), errOut.String()
}

func TestResourceTestAllUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--all", "extra"},
		{"extra", "--all"},
		{},
	} {
		code, _, errOut := runResourceTest(args...)
		if code != ExitUsage {
			t.Errorf("args %v: exit = %d; want %d", args, code, ExitUsage)
		}
		if !strings.Contains(errOut, "usage") {
			t.Errorf("args %v: stderr = %q; want usage message", args, errOut)
		}
	}
}

func TestResourceTestAllZeroResources(t *testing.T) {
	withZeroResources(t)
	code, out, _ := runResourceTestAll()
	if code != ExitOK {
		t.Fatalf("exit = %d; want 0", code)
	}
	if !strings.Contains(out, "result: 0 resources") {
		t.Fatalf("out = %q; want result: 0 resources", out)
	}
}

func TestResourceTestAllAllPass(t *testing.T) {
	resources := map[string]*preflightAdapter{
		"alpha": {res: &preflightResource{report: core.PreflightReport{Passed: true}}},
		"beta":  {res: &preflightResource{report: core.PreflightReport{Passed: true}}},
	}
	withMultipleResources(t, resources)
	code, out, _ := runResourceTestAll()
	if code != ExitOK {
		t.Fatalf("exit = %d; want 0; out %q", code, out)
	}
	if !strings.Contains(out, "ok resource alpha") {
		t.Errorf("out missing ok resource alpha: %q", out)
	}
	if !strings.Contains(out, "ok resource beta") {
		t.Errorf("out missing ok resource beta: %q", out)
	}
	if !strings.Contains(out, "result: 2 passed, 0 failed of 2 resources") {
		t.Errorf("out missing summary: %q", out)
	}
	if strings.Index(out, "ok resource alpha") >= strings.Index(out, "ok resource beta") {
		t.Errorf("alpha must appear before beta: %q", out)
	}
}

func TestResourceTestAllMixedResults(t *testing.T) {
	resources := map[string]*preflightAdapter{
		"alpha": {res: &preflightResource{report: core.PreflightReport{Passed: true}}},
		"beta": {res: &preflightResource{report: core.PreflightReport{
			Passed: false,
			Checks: []core.PreflightCheck{
				{Name: "engine", Passed: true, Detail: "ok"},
				{Name: "operator_names", Passed: false, Detail: "bad op"},
			},
		}}},
		"gamma": {openErr: errors.New("connection refused")},
	}
	withMultipleResources(t, resources)
	code, out, _ := runResourceTestAll()
	if code != ExitFailure {
		t.Fatalf("exit = %d; want 1", code)
	}
	if !strings.Contains(out, "ok resource alpha") {
		t.Errorf("out missing ok resource alpha: %q", out)
	}
	if strings.Contains(out, "check engine") {
		t.Errorf("out must not print passing check for refused resource: %q", out)
	}
	if !strings.Contains(out, `check operator_names: FAIL: "bad op"`) {
		t.Errorf("out missing failed check line: %q", out)
	}
	if !strings.Contains(out, "fail resource beta: refused by preflight") {
		t.Errorf("out missing refused line: %q", out)
	}
	if !strings.Contains(out, "fail resource gamma: connection refused") {
		t.Errorf("out missing open error line: %q", out)
	}
	if !strings.Contains(out, "result: 1 passed, 2 failed of 3 resources") {
		t.Errorf("out missing summary: %q", out)
	}
}

func TestResourceTestAllOneFailDoesNotStopOthers(t *testing.T) {
	resources := map[string]*preflightAdapter{
		"alpha": {openErr: errors.New("alpha open error")},
		"beta":  {res: &preflightResource{report: core.PreflightReport{Passed: true}}},
	}
	withMultipleResources(t, resources)
	code, out, _ := runResourceTestAll()
	if code != ExitFailure {
		t.Fatalf("exit = %d; want 1", code)
	}
	if !strings.Contains(out, "fail resource alpha") {
		t.Errorf("out missing fail resource alpha: %q", out)
	}
	if !strings.Contains(out, "ok resource beta") {
		t.Errorf("out missing ok resource beta: %q; alpha failure must not stop beta", out)
	}
}

func TestResourceTestAllSortedOrder(t *testing.T) {
	resources := map[string]*preflightAdapter{
		"zeta":  {res: &preflightResource{report: core.PreflightReport{Passed: true}}},
		"alpha": {res: &preflightResource{report: core.PreflightReport{Passed: true}}},
		"mu":    {res: &preflightResource{report: core.PreflightReport{Passed: true}}},
	}
	withMultipleResources(t, resources)
	_, out, _ := runResourceTestAll()
	alphaIdx := strings.Index(out, "ok resource alpha")
	muIdx := strings.Index(out, "ok resource mu")
	zetaIdx := strings.Index(out, "ok resource zeta")
	if alphaIdx >= muIdx || muIdx >= zetaIdx {
		t.Errorf("resources not in sorted order: %q", out)
	}
}

func TestResourceTestAllHostFormPassesAllFlag(t *testing.T) {
	installFakeHostPodman(t, "/fake/podman")
	var gotArgs []string
	savedFwd := execHostForward
	t.Cleanup(func() { execHostForward = savedFwd })
	execHostForward = func(_ context.Context, _ string, _ IO, args []string) int {
		gotArgs = args
		return ExitOK
	}
	std, _, _ := hostFormsIO(false, false)
	if code := hostResourceTest([]string{"--all"}, std); code != ExitOK {
		t.Fatalf("exit = %d; want 0", code)
	}
	want := []string{"exec", "sag", "sag", "resource", "test", "--all"}
	if !equalStringSlice(gotArgs, want) {
		t.Errorf("args = %v; want %v", gotArgs, want)
	}
}
