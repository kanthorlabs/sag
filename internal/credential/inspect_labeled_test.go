package credential

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/secret"
)

type labelListBackend struct {
	*fakeBackend
}

func (b labelListBackend) List(_ context.Context, selector map[string]string) ([]secret.Metadata, error) {
	var out []secret.Metadata
	for _, m := range b.metas {
		match := true
		for k, v := range selector {
			if m.Labels[k] != v {
				match = false
			}
		}
		if match {
			out = append(out, m)
		}
	}
	return out, nil
}

func TestInspectShowsLabeledUnreferencedSecret(t *testing.T) {
	dir := t.TempDir()
	yamlPath := writeSAGYaml(t, dir, minimalYAML)
	now := time.Now()
	be := labelListBackend{&fakeBackend{metas: map[string]secret.Metadata{
		"sag-res-canary.conn":  {Name: "sag-res-canary.conn", Labels: map[string]string{"sag.resource": "canary", "sag.role": "connection"}, CreatedAt: now},
		"sag-res-canary.extra": {Name: "sag-res-canary.extra", Labels: map[string]string{"sag.resource": "canary", "sag.role": "extra"}, CreatedAt: now},
		"sag-e2e-res-canary.x": {Name: "sag-e2e-res-canary.x", Labels: map[string]string{"sag.resource": "canary", "sag.instance": "sag-e2e"}, CreatedAt: now},
	}}}
	pm := &fakePodman{secrets: []podman.ContainerSecret{{Name: "sag-res-canary.conn"}}, running: true}

	e, err := Inspect(context.Background(), "canary", InspectOptions{SAGYaml: yamlPath, Backend: be, Podman: pm, Stderr: io.Discard})
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	var names []string
	for _, s := range e.Secrets {
		names = append(names, s.Name)
	}
	if len(e.Secrets) != 2 || e.Secrets[0].Name != "sag-res-canary.conn" || e.Secrets[1].Name != "sag-res-canary.extra" {
		t.Fatalf("secrets = %v; want sag-res-canary.conn and the labeled sag-res-canary.extra only", names)
	}
	extra := e.Secrets[1]
	if extra.Role != "extra" || !extra.Owned || extra.Exists == nil || !*extra.Exists || extra.Mounted == nil || *extra.Mounted {
		t.Errorf("extra entry = %+v; want role extra, owned, exists, not mounted", extra)
	}
}
