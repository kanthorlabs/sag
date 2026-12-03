package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/service"
)

func writeAWSConfig(t *testing.T, dir, content string) string {
	t.Helper()
	awsDir := filepath.Join(dir, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatalf("mkdir .aws: %v", err)
	}
	configPath := filepath.Join(awsDir, "config")
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write aws config: %v", err)
	}
	return awsDir
}

func setupLoginCfgDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	yaml := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	if err := os.WriteFile(filepath.Join(dir, "sag.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatalf("write sag.yaml: %v", err)
	}
	return dir
}

func withFakeLockCfgDir(t *testing.T, dir string) {
	t.Helper()
	old := buildCfgFn
	buildCfgFn = func() (service.Config, func(), error) {
		return service.Config{CfgDir: dir}, func() {}, nil
	}
	t.Cleanup(func() { buildCfgFn = old })
}

func TestLoginUsage(t *testing.T) {
	dir := setupLoginCfgDir(t)
	withFakeLockCfgDir(t, dir)

	t.Run("no_separator", func(t *testing.T) {
		var errBuf bytes.Buffer
		std := IO{Out: &bytes.Buffer{}, Err: &errBuf}
		code := callDependencyLogin([]string{"aws/myprofile", "aws", "sso", "login"}, std)
		if code != ExitUsage {
			t.Fatalf("want ExitUsage, got %d", code)
		}
		if !strings.Contains(errBuf.String(), "usage:") {
			t.Errorf("want usage line; got %q", errBuf.String())
		}
	})

	t.Run("separator_no_argv", func(t *testing.T) {
		var errBuf bytes.Buffer
		std := IO{Out: &bytes.Buffer{}, Err: &errBuf}
		code := callDependencyLogin([]string{"aws/myprofile", "--"}, std)
		if code != ExitUsage {
			t.Fatalf("want ExitUsage, got %d", code)
		}
		if !strings.Contains(errBuf.String(), "usage:") {
			t.Errorf("want usage line; got %q", errBuf.String())
		}
	})
}

func TestLoginRegisterViaFlag(t *testing.T) {
	dir := setupLoginCfgDir(t)
	withFakeLockCfgDir(t, dir)

	var outBuf bytes.Buffer
	std := IO{Out: &outBuf, Err: &bytes.Buffer{}}
	code := callDependencyLogin([]string{"aws/myprofile", "--", "granted", "sso", "login", "--profile", "myprofile"}, std)
	if code != ExitOK {
		t.Fatalf("want ExitOK, got %d", code)
	}
	if !strings.Contains(outBuf.String(), "ok login aws/myprofile") {
		t.Errorf("want ok line; got %q", outBuf.String())
	}

	data, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if !strings.Contains(string(data), "granted") {
		t.Errorf("command not written to sag.yaml; got:\n%s", string(data))
	}
}

func TestLoginDefaultRemoves(t *testing.T) {
	dir := setupLoginCfgDir(t)
	withFakeLockCfgDir(t, dir)

	codeReg := callDependencyLogin([]string{"aws/myprofile", "--", "granted", "sso", "login"}, IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}})
	if codeReg != ExitOK {
		t.Fatalf("register: want ExitOK, got %d", codeReg)
	}

	var outBuf bytes.Buffer
	std := IO{Out: &outBuf, Err: &bytes.Buffer{}}
	code := callDependencyLogin([]string{"aws/myprofile", "--default"}, std)
	if code != ExitOK {
		t.Fatalf("want ExitOK, got %d", code)
	}
	if !strings.Contains(outBuf.String(), "ok login aws/myprofile default") {
		t.Errorf("want ok default line; got %q", outBuf.String())
	}

	data, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if strings.Contains(string(data), "granted") {
		t.Errorf("command still in sag.yaml after --default; got:\n%s", string(data))
	}
}

func TestCreateDepWithoutProfile(t *testing.T) {
	dir := t.TempDir()
	withFakeLockCfgDir(t, dir)

	const awsConfigWithSSO = `[profile alpha]
sso_start_url = https://my-sso.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = ReadOnly
region = us-east-1

[profile beta]
sso_start_url = https://my-sso.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = Ops
region = us-east-1
`
	homeDir := t.TempDir()
	writeAWSConfig(t, homeDir, awsConfigWithSSO)

	old := userHomeDir
	userHomeDir = func() (string, error) { return homeDir, nil }
	t.Cleanup(func() { userHomeDir = old })

	var errBuf bytes.Buffer
	std := IO{Out: &bytes.Buffer{}, Err: &errBuf, IsTerminal: func(any) bool { return false }}
	code := callDependencyCreate([]string{"dep-a", "--kind", "aws-ssm", "--target", "i-0000000000000000", "--region", "us-east-1"}, std)
	if code != ExitFailure {
		t.Fatalf("want ExitFailure, got %d", code)
	}
	errText := errBuf.String()
	if !strings.Contains(errText, "available profiles:") {
		t.Errorf("want available profiles in output; got %q", errText)
	}
	if !strings.Contains(errText, "alpha") {
		t.Errorf("want alpha in profile list; got %q", errText)
	}
	if !strings.Contains(errText, "beta") {
		t.Errorf("want beta in profile list; got %q", errText)
	}

	t.Run("no_sso_profiles", func(t *testing.T) {
		const awsConfigNoSSO = `[profile work]
region = us-east-1
`
		homeDir2 := t.TempDir()
		writeAWSConfig(t, homeDir2, awsConfigNoSSO)
		old2 := userHomeDir
		userHomeDir = func() (string, error) { return homeDir2, nil }
		t.Cleanup(func() { userHomeDir = old2 })

		var errBuf2 bytes.Buffer
		std2 := IO{Out: &bytes.Buffer{}, Err: &errBuf2, IsTerminal: func(any) bool { return false }}
		code2 := callDependencyCreate([]string{"dep-a", "--kind", "aws-ssm", "--target", "i-0000000000000000", "--region", "us-east-1"}, std2)
		if code2 != ExitFailure {
			t.Fatalf("want ExitFailure (no profiles), got %d", code2)
		}
		if !strings.Contains(errBuf2.String(), "available profiles:") {
			t.Errorf("want available profiles line; got %q", errBuf2.String())
		}
	})
}
