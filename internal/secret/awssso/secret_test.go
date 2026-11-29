package awssso

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDPAC22_ParseAWSConfigMissingProfile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")

	content := "[profile prod]\nsso_start_url = https://example.awsapps.com/start\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := ParseAWSConfig(configPath, "staging")
	if err == nil {
		t.Fatal("ParseAWSConfig must return error for missing profile")
	}
	want := "aws profile not found: staging"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q; want it to contain %q", err.Error(), want)
	}
}

func TestDPAC22_ParseAWSConfigFileAbsent(t *testing.T) {
	dir := t.TempDir()
	_, err := ParseAWSConfig(filepath.Join(dir, "nonexistent"), "myprofile")
	if err == nil {
		t.Fatal("ParseAWSConfig must return error when file absent")
	}
	want := "aws profile not found: myprofile"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q; want it to contain %q", err.Error(), want)
	}
}
