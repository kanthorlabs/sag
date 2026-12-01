package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/scrub"
)

func TestContainerAWSBackendProfileModeNeedsStorageSecret(t *testing.T) {
	saved := paths
	t.Cleanup(func() { paths = saved })
	paths.Secrets = t.TempDir()

	cfg := &config.Config{Instance: instance.Default()}
	cfg.Storage.AWS.Region = "us-east-1"
	cfg.Storage.AWS.Profile = "storage-sso"

	_, err := containerAWSBackend(context.Background(), cfg, scrub.New(nil))
	if err == nil {
		t.Fatal("containerAWSBackend without the storage secret file = nil error; want a read error")
	}
	if !strings.Contains(err.Error(), "sag-storage-aws.sso") {
		t.Fatalf("error = %q; want it to name %s", err.Error(), "sag-storage-aws.sso")
	}
}

func TestContainerAWSBackendProfileModeReadsInstanceSecret(t *testing.T) {
	saved := paths
	t.Cleanup(func() { paths = saved })
	paths.Secrets = t.TempDir()

	inst := instance.Default()
	inst.Name = "sag-e2e"
	cfg := &config.Config{Instance: inst}
	cfg.Storage.AWS.Region = "us-east-1"
	cfg.Storage.AWS.Profile = "storage-sso"

	_, err := containerAWSBackend(context.Background(), cfg, scrub.New(nil))
	if err == nil || !strings.Contains(err.Error(), "sag-e2e-storage-aws.sso") {
		t.Fatalf("error = %v; want a read error for sag-e2e-storage-aws.sso", err)
	}
}
