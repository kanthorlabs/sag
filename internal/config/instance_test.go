package config

import (
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

const minimalWithInstance = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
instance:
`

func TestInstanceAbsentGivesDefaults(t *testing.T) {
	cfg, err := Parse([]byte(minimal))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := instance.Default()
	if cfg.Instance.Name != want.Name {
		t.Fatalf("Instance.Name = %q; want %q", cfg.Instance.Name, want.Name)
	}
	if cfg.Instance.Port != want.Port {
		t.Fatalf("Instance.Port = %d; want %d", cfg.Instance.Port, want.Port)
	}
	if cfg.Instance.Image != want.Image {
		t.Fatalf("Instance.Image = %q; want %q", cfg.Instance.Image, want.Image)
	}
}

func TestInstanceCustomName(t *testing.T) {
	cfg, err := Parse([]byte(minimal + `instance:
  name: sag-e2e
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Instance.Name != "sag-e2e" {
		t.Fatalf("Instance.Name = %q; want sag-e2e", cfg.Instance.Name)
	}
	if cfg.Instance.Port != instance.DefaultPort {
		t.Fatalf("Instance.Port = %d; want %d", cfg.Instance.Port, instance.DefaultPort)
	}
}

func TestInstanceCustomPort(t *testing.T) {
	cfg, err := Parse([]byte(minimal + `instance:
  port: 9443
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Instance.Port != 9443 {
		t.Fatalf("Instance.Port = %d; want 9443", cfg.Instance.Port)
	}
	if cfg.Instance.Name != instance.DefaultName {
		t.Fatalf("Instance.Name = %q; want %q", cfg.Instance.Name, instance.DefaultName)
	}
}

func TestInstanceCustomImage(t *testing.T) {
	cfg, err := Parse([]byte(minimal + `instance:
  image: docker.io/kanthorlabs/sag:v1.2.3
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Instance.Image != "docker.io/kanthorlabs/sag:v1.2.3" {
		t.Fatalf("Instance.Image = %q; want docker.io/kanthorlabs/sag:v1.2.3", cfg.Instance.Image)
	}
}

func TestInstanceInvalidName(t *testing.T) {
	cases := []string{
		"SAG",
		"0sag",
		"-sag",
		"sag_instance",
		"sag instance",
		"sag-instance-name-that-is-way-too-long-012",
	}
	for _, name := range cases {
		_, err := Parse([]byte(minimal + "instance:\n  name: " + name + "\n"))
		if err == nil {
			t.Fatalf("Parse with name %q: want error, got nil", name)
		}
	}
}

func TestInstancePortOutOfRange(t *testing.T) {
	cases := []string{"0", "65536", "-1"}
	for _, port := range cases {
		_, err := Parse([]byte(minimal + "instance:\n  port: " + port + "\n"))
		if err == nil {
			t.Fatalf("Parse with port %s: want error, got nil", port)
		}
	}
}

func TestInstanceEmptyImage(t *testing.T) {
	_, err := Parse([]byte(minimal + "instance:\n  image: \"\"\n"))
	if err == nil {
		t.Fatal("Parse with empty image: want error, got nil")
	}
}

func TestInstanceDefaultNamesAreByteIdentical(t *testing.T) {
	cfg, err := Parse([]byte(minimal))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Instance.Container() != "sag" {
		t.Fatalf("Container() = %q; want sag", cfg.Instance.Container())
	}
	if cfg.Instance.Volume() != "sag-state" {
		t.Fatalf("Volume() = %q; want sag-state", cfg.Instance.Volume())
	}
	if cfg.Instance.MasterKeySecret() != "sag-master-key" {
		t.Fatalf("MasterKeySecret() = %q; want sag-master-key", cfg.Instance.MasterKeySecret())
	}
}
