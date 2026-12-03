package instance

import (
	"path/filepath"
	"testing"
)

func TestDefaultNamesMatchFixedStrings(t *testing.T) {
	n := Default()
	check := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("got %q; want %q", got, want)
		}
	}
	check(n.Container(), "sag")
	check(n.Volume(), "sag-state")
	check(n.MasterKeySecret(), "sag-master-key")
	check(n.TLSCertSecret(), "sag-tls-cert")
	check(n.TLSKeySecret(), "sag-tls-key")
	check(n.ResConnSecret("mydb"), "sag-res-mydb.conn")
	check(n.ResCASecret("mydb"), "sag-res-mydb.ca")
	check(n.DepSecret("mydb"), "sag-dep-mydb.sso")
	check(n.AwsCredentialsSecret(), "sag-aws-credentials")
	check(n.PiLoginHookFile(), "sag-login.ts")
	check(n.LaunchAgent(), "net.kanthorlabs.sag")
	check(n.Quadlet(), "sag.container")
	check(n.SystemdUnit(), "sag")
	check(n.LogSubdir(), "sag")
	check(n.MCPServerKey(), "sag")
	check(n.AllowPattern(), "mcp__sag__.*")
	check(n.PortStr(), "8443")
	check(n.TCPForward(), "127.0.0.1:8443")
	check(n.HealthzURL(), "https://localhost:8443/healthz")
	check(n.MCPURL(), "https://localhost:8443/mcp")
	check(n.Label(), "sag.instance=sag")
}

func TestNonDefaultInstanceNames(t *testing.T) {
	n := Names{Name: "sag-e2e", Port: 8444, Image: "docker.io/kanthorlabs/sag:main"}
	check := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("got %q; want %q", got, want)
		}
	}
	check(n.Container(), "sag-e2e")
	check(n.Volume(), "sag-e2e-state")
	check(n.MasterKeySecret(), "sag-e2e-master-key")
	check(n.TLSCertSecret(), "sag-e2e-tls-cert")
	check(n.TLSKeySecret(), "sag-e2e-tls-key")
	check(n.ResConnSecret("db"), "sag-e2e-res-db.conn")
	check(n.ResCASecret("db"), "sag-e2e-res-db.ca")
	check(n.DepSecret("dep"), "sag-e2e-dep-dep.sso")
	check(n.AwsCredentialsSecret(), "sag-e2e-aws-credentials")
	check(n.PiLoginHookFile(), "sag-e2e-login.ts")
	check(n.LaunchAgent(), "net.kanthorlabs.sag-e2e")
	check(n.Quadlet(), "sag-e2e.container")
	check(n.SystemdUnit(), "sag-e2e")
	check(n.LogSubdir(), "sag-e2e")
	check(n.MCPServerKey(), "sag-e2e")
	check(n.AllowPattern(), "mcp__sag-e2e__.*")
	check(n.PortStr(), "8444")
	check(n.TCPForward(), "127.0.0.1:8444")
	check(n.HealthzURL(), "https://localhost:8444/healthz")
	check(n.MCPURL(), "https://localhost:8444/mcp")
	check(n.Label(), "sag.instance=sag-e2e")
}

func TestDefaultIsDefault(t *testing.T) {
	if !Default().IsDefault() {
		t.Fatal("Default().IsDefault() = false; want true")
	}
	n := Names{Name: "sag-e2e", Port: 8444}
	if n.IsDefault() {
		t.Fatal("non-default instance IsDefault() = true; want false")
	}
}

func TestValidateName(t *testing.T) {
	valid := []string{"sag", "sag-e2e", "a", "z0", "sag-instance-name-01"}
	for _, name := range valid {
		if err := ValidateName(name); err != nil {
			t.Fatalf("ValidateName(%q) = %v; want nil", name, err)
		}
	}

	invalid := []string{"", "SAG", "0sag", "-sag", "sag_e2e", "sag instance", "sag-instance-name-that-is-way-too-long-012"}
	for _, name := range invalid {
		if err := ValidateName(name); err == nil {
			t.Fatalf("ValidateName(%q) = nil; want error", name)
		}
	}
}

func TestSkillFile(t *testing.T) {
	n := Default()
	dir := "/home/user/.config/claude"
	got := n.SkillFile(dir)
	want := filepath.Join(dir, "skills", "sag", "SKILL.md")
	if got != want {
		t.Fatalf("SkillFile = %q; want %q", got, want)
	}

	n2 := Names{Name: "sag-e2e", Port: 8444}
	got2 := n2.SkillFile(dir)
	want2 := filepath.Join(dir, "skills", "sag-e2e", "SKILL.md")
	if got2 != want2 {
		t.Fatalf("SkillFile non-default = %q; want %q", got2, want2)
	}
}

func TestParseResConnSecret(t *testing.T) {
	n := Default()

	res, ok := n.ParseResConnSecret("sag-res-mydb.conn")
	if !ok || res != "mydb" {
		t.Fatalf("ParseResConnSecret: got %q, %v; want mydb, true", res, ok)
	}

	_, ok = n.ParseResConnSecret("sag-res-mydb.ca")
	if ok {
		t.Fatal("ParseResConnSecret .ca: got ok=true; want false")
	}

	_, ok = n.ParseResConnSecret("other-res-mydb.conn")
	if ok {
		t.Fatal("ParseResConnSecret wrong prefix: got ok=true; want false")
	}

	n2 := Names{Name: "sag-e2e", Port: 8444}
	res2, ok2 := n2.ParseResConnSecret("sag-e2e-res-db.conn")
	if !ok2 || res2 != "db" {
		t.Fatalf("ParseResConnSecret non-default: got %q, %v; want db, true", res2, ok2)
	}
	_, ok3 := n2.ParseResConnSecret("sag-res-db.conn")
	if ok3 {
		t.Fatal("ParseResConnSecret cross-instance: got ok=true; want false")
	}
}
