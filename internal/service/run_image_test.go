package service

import (
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestRunImageUsesReleaseImageWithoutOverride(t *testing.T) {
	cfg := Config{Image: "localhost/sag:release"}
	if got := cfg.runImage(); got != "localhost/sag:release" {
		t.Fatalf("runImage() = %q; want localhost/sag:release", got)
	}
}

func TestRunImageUsesReleaseImageForNamedInstance(t *testing.T) {
	cfg := Config{Instance: instance.Names{Name: "sag-e2e", Port: 8444}, Image: "localhost/sag:release"}
	if got := cfg.runImage(); got != "localhost/sag:release" {
		t.Fatalf("runImage() = %q; want localhost/sag:release", got)
	}
}

func TestRunImageUsesInstanceOverride(t *testing.T) {
	cfg := Config{Instance: instance.Names{Name: "sag-e2e", Port: 8444, Image: "localhost/sag:pinned"}, Image: "localhost/sag:release"}
	if got := cfg.runImage(); got != "localhost/sag:pinned" {
		t.Fatalf("runImage() = %q; want localhost/sag:pinned", got)
	}
}
