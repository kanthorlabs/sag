package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/storagesecret"
)

func TestContainerAWSBackendProfileModeNeedsStorageSecret(t *testing.T) {
	saved := paths
	t.Cleanup(func() { paths = saved })
	paths.Secrets = t.TempDir()

	cfg := &config.Config{}
	cfg.Storage.AWS.Region = "us-east-1"
	cfg.Storage.AWS.Profile = "storage-sso"

	_, err := containerAWSBackend(context.Background(), cfg, scrub.New(nil))
	if err == nil {
		t.Fatal("containerAWSBackend without the storage secret file = nil error; want a read error")
	}
	if !strings.Contains(err.Error(), storagesecret.SecretName) {
		t.Fatalf("error = %q; want it to name %s", err.Error(), storagesecret.SecretName)
	}
}
