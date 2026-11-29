//go:build integration

package podman_test

import (
	"context"
	"errors"
	"testing"
	"time"

	ipodman "github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/secret"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
)

func TestSGAC07_PodmanGroupStorage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	r := ipodman.Runner{Path: "podman"}
	b := secretpodman.NewGroup(r)

	const item = "sag-test-sg-integration"
	const group = "test"
	labels := map[string]string{"sag.group": group}

	t.Cleanup(func() {
		cleanCtx := context.Background()
		b.Delete(cleanCtx, item)
	})

	b.Delete(ctx, item)

	if err := b.InitGroup(ctx, item, labels); err != nil {
		t.Fatalf("InitGroup: %v", err)
	}

	blob, token, err := b.ReadGroup(ctx, item)
	if err != nil {
		t.Fatalf("ReadGroup: %v", err)
	}
	if string(blob) != "{}" {
		t.Errorf("ReadGroup blob = %q, want {}", blob)
	}
	if token == "" {
		t.Fatal("ReadGroup token is empty")
	}

	newBlob := []byte(`{"orders.conn":"postgres://localhost/orders"}`)
	if err := b.WriteGroup(ctx, item, token, newBlob, labels); err != nil {
		t.Fatalf("WriteGroup: %v", err)
	}

	meta, err := b.Metadata(ctx, item)
	if err != nil {
		t.Fatalf("Metadata after WriteGroup: %v", err)
	}
	if meta.Labels["sag.group"] != group {
		t.Errorf("label sag.group = %q after WriteGroup, want %q", meta.Labels["sag.group"], group)
	}

	if err := b.WriteGroup(ctx, item, token, []byte(`{"stale":"v"}`), labels); !errors.Is(err, secret.ErrConflict) {
		t.Errorf("WriteGroup with old token: want ErrConflict, got %v", err)
	}

	blob2, _, err := b.ReadGroup(ctx, item)
	if err != nil {
		t.Fatalf("ReadGroup after conflict check: %v", err)
	}
	if string(blob2) != string(newBlob) {
		t.Errorf("value changed after ErrConflict: got %q, want %q", blob2, newBlob)
	}

	if err := b.InitGroup(ctx, item, labels); err != nil {
		t.Fatalf("second InitGroup must return nil: %v", err)
	}
}
