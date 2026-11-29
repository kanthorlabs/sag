//go:build integration

package awssm_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssm"
)

func TestAWSGroupStorage(t *testing.T) {
	endpoint := os.Getenv("AWS_ENDPOINT_URL_SECRETS_MANAGER")
	if endpoint == "" {
		t.Skip("AWS_ENDPOINT_URL_SECRETS_MANAGER not set; skipping LocalStack integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatalf("LoadDefaultConfig: %v", err)
	}
	b := awssm.New(cfg)

	const item = "sag-test-sg-integration-awssm"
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

	blob2, token2, err := b.ReadGroup(ctx, item)
	if err != nil {
		t.Fatalf("ReadGroup after write: %v", err)
	}
	if string(blob2) != string(newBlob) {
		t.Errorf("ReadGroup after write = %q, want %q", blob2, newBlob)
	}
	if token2 == token {
		t.Error("token must change after WriteGroup")
	}

	staleErr := b.WriteGroup(ctx, item, token, []byte(`{"stale":"v"}`), labels)
	if !errors.Is(staleErr, secret.ErrConflict) {
		t.Errorf("WriteGroup with old token: want ErrConflict, got %v", staleErr)
	}

	blob3, _, err := b.ReadGroup(ctx, item)
	if err != nil {
		t.Fatalf("ReadGroup after conflict: %v", err)
	}
	if string(blob3) != string(newBlob) {
		t.Errorf("value changed after ErrConflict: got %q, want %q", blob3, newBlob)
	}

	if err := b.InitGroup(ctx, item, labels); err != nil {
		t.Fatalf("second InitGroup must return nil: %v", err)
	}

	meta, err := b.Metadata(ctx, item)
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if meta.Labels["sag.group"] != group {
		t.Errorf("tag sag.group = %q after WriteGroup, want %q", meta.Labels["sag.group"], group)
	}
	if len(meta.Labels) != 1 {
		t.Errorf("got %d tags, want 1 (only sag.group)", len(meta.Labels))
	}
}
