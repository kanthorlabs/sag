//go:build devxe2e

package devx_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func runSAGOutput(t *testing.T, ctx context.Context, args ...string) ([]byte, error) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		return nil, err
	}
	out, err := dxh.NewProductRunner(t).Output(ctx, bin, args...)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return out, fmt.Errorf("%w; stderr: %s", err, exitErr.Stderr)
	}
	return out, err
}

func runSAG(t *testing.T, ctx context.Context, stdin []byte, args ...string) (int, string) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("TestBinary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()
	env, err := dxh.ChildEnv(os.Environ(), groupDir)
	if err != nil {
		t.Fatalf("ChildEnv: %v", err)
	}
	env = append(env, "PATH="+dxh.TestPATH(binDir))

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("runSAG(%v): %v", args, runErr)
		}
	}
	return code, out.String()
}

func runSAGWithEnv(t *testing.T, ctx context.Context, stdin []byte, extraEnv []string, args ...string) (int, string) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("TestBinary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()
	baseEnv := append(os.Environ(), extraEnv...)
	env, err := dxh.ChildEnv(baseEnv, groupDir)
	if err != nil {
		t.Fatalf("ChildEnv: %v", err)
	}
	env = append(env, "PATH="+dxh.TestPATH(binDir))

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("runSAGWithEnv(%v): %v", args, runErr)
		}
	}
	return code, out.String()
}

func runSAGWithExtraEnv(t *testing.T, ctx context.Context, stdin []byte, extraEnv []string, args ...string) (int, string) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("TestBinary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()

	baseEnv := append(append([]string{}, os.Environ()...), extraEnv...)
	env, err := dxh.ChildEnv(baseEnv, groupDir)
	if err != nil {
		t.Fatalf("ChildEnv: %v", err)
	}
	env = append(env, "PATH="+dxh.TestPATH(binDir))

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("runSAGWithExtraEnv(%v): %v", args, runErr)
		}
	}
	return code, out.String()
}

func runSAGSeparate(t *testing.T, ctx context.Context, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	bin, binErr := dxh.TestBinary()
	if binErr != nil {
		t.Fatalf("TestBinary: %v", binErr)
	}

	groupDir := t.TempDir()
	binDir := t.TempDir()
	env, envErr := dxh.ChildEnv(os.Environ(), groupDir)
	if envErr != nil {
		t.Fatalf("ChildEnv: %v", envErr)
	}
	env = append(env, "PATH="+dxh.TestPATH(binDir))

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	err = cmd.Run()
	return stdoutBuf.String(), stderrBuf.String(), err
}

func runSAGSeparateRecorded(t *testing.T, ctx context.Context, args ...string) (stdout, stderr, shimDir string, err error) {
	t.Helper()
	bin, binErr := dxh.TestBinary()
	if binErr != nil {
		t.Fatalf("TestBinary: %v", binErr)
	}

	root, rootErr := dxh.RepoRoot()
	if rootErr != nil {
		t.Fatalf("RepoRoot: %v", rootErr)
	}

	groupDir := t.TempDir()
	binDir := t.TempDir()

	if shimErr := dxh.BuildPodmanShim(root, binDir); shimErr != nil {
		t.Fatalf("BuildPodmanShim: %v", shimErr)
	}

	t.Setenv("SAG_TEST_PODMAN_PATH", filepath.Join(binDir, "podman"))

	env, envErr := dxh.ChildEnv(os.Environ(), groupDir)
	if envErr != nil {
		t.Fatalf("ChildEnv: %v", envErr)
	}
	env = append(env, "PATH="+dxh.TestPATH(binDir))

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	err = cmd.Run()
	return stdoutBuf.String(), stderrBuf.String(), binDir, err
}

func healthzOK(ctx context.Context, caPath string) error {
	pem, err := os.ReadFile(caPath)
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return fmt.Errorf("ca.pem: no certificate found")
	}
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
		Timeout: 5 * time.Second,
	}

	deadline := time.Now().Add(30 * time.Second)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://localhost:8443/healthz", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("healthz timeout: %w", err)
			}
			return fmt.Errorf("healthz timeout: status %d", resp.StatusCode)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func secretExists(ctx context.Context, t *testing.T, name string) bool {
	t.Helper()
	r := dxh.NewRunner()
	out, err := r.Output(ctx, "podman", "secret", "ls", "--filter", "name=^"+name+"$", "--format", "{{.Name}}")
	if err != nil {
		t.Fatalf("podman secret ls %s: %v", name, err)
	}
	return strings.TrimSpace(string(out)) == name
}

func canaryPGPort(ctx context.Context, r dxh.Runner) (string, error) {
	out, err := r.Output(ctx, "podman", "port", "sag-canary-pg", "5432/tcp")
	if err != nil {
		return "", fmt.Errorf("podman port sag-canary-pg 5432/tcp: %w", err)
	}
	line := strings.TrimSpace(string(out))
	if i := strings.LastIndex(line, ":"); i >= 0 {
		return line[i+1:], nil
	}
	return "", fmt.Errorf("unexpected port output: %q", line)
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

func portString(port int) string {
	return fmt.Sprintf("%d", port)
}

func countWarnLines(output string) int {
	count := 0
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "warn ") {
			count++
		}
	}
	return count
}

func runSetsid(ctx context.Context, bin string, env []string, args ...string) (int, string) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		}
	}
	return code, out.String()
}

func runSAGSetsid(t *testing.T, ctx context.Context, stdin []byte, args ...string) (int, string) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("TestBinary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()
	env, err := dxh.ChildEnv(os.Environ(), groupDir)
	if err != nil {
		t.Fatalf("ChildEnv: %v", err)
	}
	env = append(env, "PATH="+dxh.TestPATH(binDir))

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	runErr := cmd.Run()
	code := 0
	if runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("runSAGSetsid(%v): %v", args, runErr)
		}
	}
	return code, out.String()
}
