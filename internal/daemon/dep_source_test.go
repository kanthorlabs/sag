package daemon

import (
	"io"
	"log/slog"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
)

func TestDepSourceForWithoutDependenciesIsNil(t *testing.T) {
	sup := NewDepSupervisor(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if src := depSourceFor(&config.Config{}, sup); src != nil {
		t.Fatalf("depSourceFor = %v; want nil so that tools/list matches section 13.3", src)
	}
}

func TestDepSourceForWithDependencyIsSupervisor(t *testing.T) {
	sup := NewDepSupervisor(slog.New(slog.NewTextHandler(io.Discard, nil)))
	cfg := &config.Config{Dependencies: map[string]config.Dependency{"bastion": {}}}
	if src := depSourceFor(cfg, sup); src != sup {
		t.Fatalf("depSourceFor = %v; want the supervisor", src)
	}
}
