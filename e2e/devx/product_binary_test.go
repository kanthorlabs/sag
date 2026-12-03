//go:build devxe2e

package devx_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func worktreeRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func testProductBinary(t *testing.T, ctx context.Context, groupDir, binDir string) {
	t.Run("DXAC33_ProductBinary", func(t *testing.T) {
		root, err := worktreeRoot()
		if err != nil {
			t.Fatalf("worktreeRoot: %v", err)
		}
		sagBin := filepath.Join(root, "bin", "sag")
		sagTestBin := filepath.Join(root, "bin", "sag-devxtest")

		for _, tc := range []struct {
			bin     string
			wantTag bool
		}{
			{sagBin, false},
			{sagTestBin, true},
		} {
			if _, err := os.Stat(tc.bin); err != nil {
				t.Fatalf("binary not found: %s: %v", tc.bin, err)
			}
			vmOut, err := exec.CommandContext(ctx, "go", "version", "-m", tc.bin).Output()
			if err != nil {
				t.Fatalf("go version -m %s: %v", tc.bin, err)
			}
			hasTag := strings.Contains(string(vmOut), "-tags=devxtest")
			if tc.wantTag && !hasTag {
				t.Errorf("build setting -tags=devxtest not found in %s", tc.bin)
			}
			if !tc.wantTag && hasTag {
				t.Errorf("build setting -tags=devxtest found in %s; want absent", tc.bin)
			}
		}

		lsCmd := exec.CommandContext(ctx, "git", "ls-files")
		lsCmd.Dir = root
		lsOut, err := lsCmd.Output()
		if err != nil {
			t.Fatalf("git ls-files: %v", err)
		}
		var showSecretFiles []string
		for _, line := range strings.Split(strings.TrimSpace(string(lsOut)), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "docs/") {
				continue
			}
			if !strings.HasSuffix(line, ".go") || strings.HasSuffix(line, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, line))
			if err != nil {
				t.Fatalf("read %s: %v", line, err)
			}
			if strings.Contains(string(raw), "--showsecret") {
				showSecretFiles = append(showSecretFiles, line)
			}
		}
		if len(showSecretFiles) != 1 {
			t.Errorf("want exactly one non-test source file containing --showsecret; got %d: %v", len(showSecretFiles), showSecretFiles)
		} else if !strings.Contains(showSecretFiles[0], "podman") {
			t.Errorf("the file containing --showsecret must be the Podman ReadGroup file; got %s", showSecretFiles[0])
		}

		testProductIgnoresTesthooks(t, ctx, groupDir, binDir, sagBin)
	})
}

func testProductIgnoresTesthooks(t *testing.T, ctx context.Context, groupDir, binDir, sagBin string) {
	t.Helper()
	productCfgDir := t.TempDir()
	port, err := dxh.FindFreePort()
	if err != nil {
		t.Fatalf("DXAC33: free port: %v", err)
	}
	names := dxh.ProductInstanceNames(port)
	if err := dxh.WriteSuiteConfig(productCfgDir, names); err != nil {
		t.Fatalf("DXAC33: write product config: %v", err)
	}

	r := dxh.NewRunner()
	t.Cleanup(func() {
		tcfg := dxh.TeardownConfig{Home: os.Getenv("HOME"), UID: fmt.Sprintf("%d", os.Getuid()), Names: names}
		if err := dxh.Teardown(context.Background(), r, tcfg); err != nil {
			t.Errorf("DXAC33: product instance teardown: %v", err)
		}
	})

	env, err := dxh.ChildEnv(os.Environ(), groupDir)
	if err != nil {
		t.Fatalf("DXAC33: child env: %v", err)
	}
	var filteredEnv []string
	for _, e := range env {
		if !strings.HasPrefix(e, "SAG_CONFIG_DIR=") {
			filteredEnv = append(filteredEnv, e)
		}
	}
	env = append(filteredEnv, "SAG_CONFIG_DIR="+productCfgDir)
	env = append(env, "PATH="+dxh.TestPATH(binDir))
	env = append(env, "SAG_TEST_IMAGE=nonexistent-image-dxac33-should-not-use")
	env = append(env, "SAG_TEST_REGISTRY=nonexistent-registry.dxac33.example.com")

	cmd := exec.CommandContext(ctx, sagBin, "bootstrap",
		"--autostart", "no",
		"--agent-setup", "claude-code=no",
		"--agent-setup", "pi=no")
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("DXAC33: bin/sag bootstrap with SAG_TEST hooks: %v\n%s", err, out)
	}

	imgOut, err := r.Output(ctx, "podman", "container", "inspect", names.Container(), "--format", "{{.ImageName}}")
	if err != nil {
		t.Fatalf("DXAC33: podman container inspect %s: %v", names.Container(), err)
	}
	imageName := strings.TrimSpace(string(imgOut))
	if strings.Contains(imageName, "nonexistent") {
		t.Fatalf("DXAC33: container uses SAG_TEST_IMAGE %q; product must ignore SAG_TEST_* variables", imageName)
	}
}
