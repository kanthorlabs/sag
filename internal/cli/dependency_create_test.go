package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
	"go.yaml.in/yaml/v3"

	_ "github.com/kanthorlabs/sag/internal/dep/awsssm"
)

const depTestSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
`

const depTestAWSConfig = `[profile p]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = ReadOnly
`

func setupDepTestHome(t *testing.T) (cfgDir, homeDir string) {
	t.Helper()
	cfgDir = t.TempDir()
	homeDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(depTestSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	awsDir := filepath.Join(homeDir, ".aws")
	if err := os.MkdirAll(filepath.Join(awsDir, "sso", "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(awsDir, "config"), []byte(depTestAWSConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return
}

func withFakeLockCfg(t *testing.T, cfg service.Config) {
	t.Helper()
	old := buildCfgFn
	buildCfgFn = func() (service.Config, func(), error) {
		return cfg, func() {}, nil
	}
	t.Cleanup(func() { buildCfgFn = old })
}

func callDependencyCreate(args []string, std IO) int {
	fs := dependencyCreateNewFlags()
	positionals, _ := parseInterspersed(fs, args)
	return dependencyCreateRun(fs, positionals, std)
}

func TestCreateDepAWSSSMFlagRouting(t *testing.T) {
	cfgDir, homeDir := setupDepTestHome(t)
	t.Setenv("HOME", homeDir)
	withFakeLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}

	code := callDependencyCreate([]string{
		"bastion", "--kind", "aws-ssm",
		"--target", "i-0123456789abcdef0",
		"--region", "eu-central-1",
		"--profile", "p",
		"--accept-failed-check",
	}, std)

	if code == ExitUsage {
		t.Fatalf("callDependencyCreate exited %d (ExitUsage); --kind must be accepted by the aws-ssm path", code)
	}

	data, err := os.ReadFile(filepath.Join(cfgDir, "sag.yaml"))
	if err != nil {
		t.Fatalf("read sag.yaml: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parse sag.yaml: %v", err)
	}
	deps, _ := doc["dependencies"].(map[string]any)
	if deps == nil {
		t.Fatalf("sag.yaml has no dependencies section; content:\n%s", data)
	}
	bastion, _ := deps["bastion"].(map[string]any)
	if bastion == nil {
		t.Fatalf("sag.yaml missing dependencies.bastion; deps=%v", deps)
	}
	want := map[string]string{
		"kind":    "aws-ssm",
		"target":  "i-0123456789abcdef0",
		"region":  "eu-central-1",
		"profile": "p",
	}
	for k, v := range want {
		if got, _ := bastion[k].(string); got != v {
			t.Errorf("dependencies.bastion.%s = %q; want %q", k, got, v)
		}
	}
}

func TestDependencyRefreshFlagRouting(t *testing.T) {
	cfgDir, homeDir := setupDepTestHome(t)
	t.Setenv("HOME", homeDir)

	sagWithDep := depTestSAGYAML + `dependencies:
  bastion:
    kind: aws-ssm
    target: i-0abc
    region: us-east-1
    profile: p
`
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(sagWithDep), 0o644); err != nil {
		t.Fatal(err)
	}

	withFakeLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}

	code := callDependencyRefresh([]string{"bastion"}, std)

	if code == ExitUsage {
		t.Fatalf("callDependencyRefresh exited %d (ExitUsage); 'sag dependency refresh <dep>' must route correctly", code)
	}
}

func TestResourceCreateViaFlagRouting(t *testing.T) {
	cfgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(depTestSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	withFakeNoLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})
	withFakeLockCfg(t, service.Config{
		Podman: podman.Runner{Path: "/dev/null"},
		CfgDir: cfgDir,
	})

	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        &bytes.Buffer{},
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}

	code := callResourceCreate([]string{
		"db", "--kind", "postgres", "--via", "bastion",
		"--accept-failed-check", "--stdin",
	}, std)

	if code == ExitUsage {
		t.Fatalf("callResourceCreate exited %d (ExitUsage); --via flag must not produce usage error", code)
	}
}

func TestDependencyCreateNonDepKindRefusal(t *testing.T) {
	errOut := &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        &bytes.Buffer{},
		Err:        errOut,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}
	code := callDependencyCreate([]string{"db", "--kind", "postgres"}, std)
	if code != ExitUsage {
		t.Fatalf("dependency create --kind postgres = %d; want ExitUsage", code)
	}
	if !strings.Contains(errOut.String(), "unknown dependency kind") {
		t.Errorf("stderr = %q; want 'unknown dependency kind' message", errOut.String())
	}
}
