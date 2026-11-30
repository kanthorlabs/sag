package cloud

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAWSSupported(t *testing.T) {
	if AWS.Name() != "aws" {
		t.Fatalf("AWS.Name() = %q; want aws", AWS.Name())
	}
	if !AWS.Supported() {
		t.Fatal("AWS.Supported() = false; want true")
	}
}

func TestAzUnsupported(t *testing.T) {
	if Az.Name() != "az" {
		t.Fatalf("Az.Name() = %q; want az", Az.Name())
	}
	if Az.Supported() {
		t.Fatal("Az.Supported() = true; want false")
	}
}

func TestGCloudUnsupported(t *testing.T) {
	if GCloud.Name() != "gcloud" {
		t.Fatalf("GCloud.Name() = %q; want gcloud", GCloud.Name())
	}
	if GCloud.Supported() {
		t.Fatal("GCloud.Supported() = true; want false")
	}
}

func TestAWSInPATH(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "aws")
	if err := os.WriteFile(name, []byte("#!/bin/sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !AWS.InPATH(dir) {
		t.Fatal("AWS.InPATH: want true with stub in PATH")
	}
	if AWS.InPATH(t.TempDir()) {
		t.Fatal("AWS.InPATH: want false with empty dir")
	}
}

func TestAzInPATH(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "az")
	if err := os.WriteFile(name, []byte("#!/bin/sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !Az.InPATH(dir) {
		t.Fatal("Az.InPATH: want true with stub in PATH")
	}
}

func TestAWSSSOProfiles(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	content := `[profile alpha]
sso_start_url = https://my-sso.awsapps.com/start
sso_region = us-east-1
sso_account_id = 123456789012
sso_role_name = Developer

[profile beta]
sso_session = my-session

[sso-session my-session]
sso_start_url = https://my-sso.awsapps.com/start
sso_region = us-east-1

[profile plain]
region = us-east-1
`
	if err := os.WriteFile(cfg, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	profiles, err := AWS.SSOProfiles(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 {
		t.Fatalf("SSOProfiles len = %d; want 2; got %v", len(profiles), profiles)
	}
	if profiles[0] != "alpha" {
		t.Errorf("profiles[0] = %q; want alpha", profiles[0])
	}
	if profiles[1] != "beta" {
		t.Errorf("profiles[1] = %q; want beta", profiles[1])
	}
}

func TestAWSSSOProfilesAbsentFile(t *testing.T) {
	profiles, err := AWS.SSOProfiles("/nonexistent/path/config")
	if err != nil {
		t.Fatalf("want nil error for absent file; got %v", err)
	}
	if len(profiles) != 0 {
		t.Fatalf("want empty profiles for absent file; got %v", profiles)
	}
}
