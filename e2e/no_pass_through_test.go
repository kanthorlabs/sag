//go:build e2e

package e2e

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	sagModule         = "github.com/kanthorlabs/sag"
	passThroughPkg    = sagModule + "/e2e/conformance/passthrough"
	testOnlyPkgPrefix = sagModule + "/e2e/"
	cliRunSymbol      = sagModule + "/internal/cli.Run"
	sagBinaryPath     = "/usr/local/bin/sag"
)

func init() {
	harness.Register(harness.AC{
		ID:    "AC07",
		Phase: harness.PhaseParallel,
		Run:   runNoPassThrough,
	})
}

func runNoPassThrough(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	conformanceDeps := strings.Fields(goTool(ctx, t, env, "list", "-deps", "./e2e/conformance/cmd/sag-conformance"))
	if !slices.Contains(conformanceDeps, passThroughPkg) {
		t.Fatalf("go list -deps of sag-conformance does not list %s; the check cannot detect the package", passThroughPkg)
	}
	for _, dep := range strings.Fields(goTool(ctx, t, env, "list", "-deps", "./cmd/sag")) {
		if strings.HasPrefix(dep, testOnlyPkgPrefix) {
			t.Errorf("go list -deps ./cmd/sag lists test-only package %s", dep)
		}
	}

	conformanceSymbols := symbolTable(ctx, t, env, harness.ConformanceImage, "conformance")
	if !strings.Contains(conformanceSymbols, passThroughPkg+".") {
		t.Fatalf("symbol table of %s has no %s symbol; the check cannot detect the package", harness.ConformanceImage, passThroughPkg)
	}
	product := symbolTable(ctx, t, env, env.Image(), "product")
	if !strings.Contains(product, cliRunSymbol) {
		t.Fatalf("symbol table of %s has no %s; the binary has no readable symbol table", env.Image(), cliRunSymbol)
	}
	for _, line := range strings.Split(product, "\n") {
		if strings.Contains(line, testOnlyPkgPrefix) || strings.Contains(line, "passthrough") {
			t.Errorf("symbol table of %s holds %q", env.Image(), line)
		}
	}
}

func goTool(ctx context.Context, t *testing.T, env harness.Env, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = env.RepoRoot()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func symbolTable(ctx context.Context, t *testing.T, env harness.Env, image, label string) string {
	t.Helper()
	name := env.ContainerName("ac07-" + label)
	if res, err := env.Podman(ctx, "create", "--name", name, image); err != nil || res.ExitCode != 0 {
		t.Fatalf("podman create %s: %v %s", image, err, res.Stderr)
	}
	defer env.Podman(context.WithoutCancel(ctx), "rm", "--force", "--volumes", name)
	bin := filepath.Join(t.TempDir(), "sag")
	if res, err := env.Podman(ctx, "cp", name+":"+sagBinaryPath, bin); err != nil || res.ExitCode != 0 {
		t.Fatalf("podman cp %s:%s: %v %s", name, sagBinaryPath, err, res.Stderr)
	}
	return goTool(ctx, t, env, "tool", "nm", bin)
}
