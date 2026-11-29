package credential

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/kanthorlabs/sag/internal/dep/awsssm"
	"github.com/kanthorlabs/sag/internal/secret"
)

const baseYAMLWithDep = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0000000000000000
    region: us-east-1
    profile: myprofile
resources: {}
`

const baseYAMLTwoDeps = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0000000000000000
    region: us-east-1
    profile: myprofile
  dep-b:
    kind: aws-ssm
    target: i-0000000000000000
    region: us-east-1
    profile: myprofile
resources: {}
`

func TestRegisterLogin(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, baseYAML)

	argv := []string{"granted", "sso", "login", "--profile", "myprofile"}
	if err := RegisterLogin(context.Background(), "aws/myprofile", argv, dir); err != nil {
		t.Fatalf("RegisterLogin: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"logins:", "aws/myprofile:", "command:", "granted"} {
		if !strings.Contains(text, want) {
			t.Errorf("sag.yaml missing %q; got:\n%s", want, text)
		}
	}

	argv2 := []string{"aws", "sso", "login", "--profile", "myprofile"}
	if err := RegisterLogin(context.Background(), "aws/myprofile", argv2, dir); err != nil {
		t.Fatalf("RegisterLogin (replace): %v", err)
	}
	data2, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	text2 := string(data2)
	if strings.Contains(text2, "granted") {
		t.Errorf("old command still present after replace; got:\n%s", text2)
	}
	if !strings.Contains(text2, "aws") {
		t.Errorf("new command missing after replace; got:\n%s", text2)
	}
}

func TestRemoveLogin(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, baseYAML)

	argv := []string{"granted", "sso", "login", "--profile", "myprofile"}
	if err := RegisterLogin(context.Background(), "aws/myprofile", argv, dir); err != nil {
		t.Fatalf("RegisterLogin: %v", err)
	}

	if err := RemoveLogin(context.Background(), "aws/myprofile", dir); err != nil {
		t.Fatalf("RemoveLogin: %v", err)
	}

	data, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if strings.Contains(string(data), "aws/myprofile") {
		t.Errorf("key still present after RemoveLogin; got:\n%s", string(data))
	}

	if err := RemoveLogin(context.Background(), "aws/myprofile", dir); err != nil {
		t.Fatalf("RemoveLogin on absent key must exit 0: %v", err)
	}
}

func TestDeleteDepCleansLogins(t *testing.T) {
	t.Run("sole_user_removes_entry", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, baseYAMLWithDep)

		argv := []string{"granted", "sso", "login", "--profile", "myprofile"}
		if err := RegisterLogin(context.Background(), "aws/myprofile", argv, dir); err != nil {
			t.Fatalf("RegisterLogin: %v", err)
		}

		ds := &deleteStorage{metas: make(map[string]secret.Metadata)}
		opts := DeleteDepOptions{
			CfgDir:  dir,
			Backend: ds,
			Out:     io.Discard,
			Err:     io.Discard,
		}
		tty := writeTTY(t, "dep-a\n")
		if err := DeleteDependency(context.Background(), "dep-a", tty, opts); err != nil {
			t.Fatalf("DeleteDependency: %v", err)
		}

		data, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
		if strings.Contains(string(data), "aws/myprofile") {
			t.Errorf("logins entry still present after sole dep deleted; got:\n%s", string(data))
		}
	})

	t.Run("shared_profile_keeps_entry", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, baseYAMLTwoDeps)

		argv := []string{"granted", "sso", "login", "--profile", "myprofile"}
		if err := RegisterLogin(context.Background(), "aws/myprofile", argv, dir); err != nil {
			t.Fatalf("RegisterLogin: %v", err)
		}

		ds := &deleteStorage{metas: make(map[string]secret.Metadata)}
		opts := DeleteDepOptions{
			CfgDir:  dir,
			Backend: ds,
			Out:     io.Discard,
			Err:     io.Discard,
		}
		tty := writeTTY(t, "dep-a\n")
		if err := DeleteDependency(context.Background(), "dep-a", tty, opts); err != nil {
			t.Fatalf("DeleteDependency: %v", err)
		}

		data, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
		if !strings.Contains(string(data), "aws/myprofile") {
			t.Errorf("logins entry removed when dep-b still uses profile; got:\n%s", string(data))
		}
	})

	t.Run("no_logins_entry_exits_ok", func(t *testing.T) {
		dir := t.TempDir()
		writeSAGYAML(t, dir, baseYAMLWithDep)

		ds := &deleteStorage{metas: make(map[string]secret.Metadata)}
		opts := DeleteDepOptions{
			CfgDir:  dir,
			Backend: ds,
			Out:     io.Discard,
			Err:     io.Discard,
		}
		tty := writeTTY(t, "dep-a\n")
		if err := DeleteDependency(context.Background(), "dep-a", tty, opts); err != nil {
			t.Fatalf("DeleteDependency with no logins entry: %v", err)
		}
	})
}
