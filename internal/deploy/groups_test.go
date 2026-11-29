package deploy

import (
	"slices"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
)

func TestSGAC09_GroupItemMountedOnce(t *testing.T) {
	const item = "sag-test-sg-personal"
	cfg := &config.Config{
		Resources: map[string]config.Resource{
			"orders": {Connection: config.SecretRef(item + "#orders.conn")},
			"users":  {Connection: config.SecretRef(item + "#users.conn")},
		},
	}
	mounts := SecretMounts(cfg)
	count := 0
	for _, m := range mounts {
		if m == item {
			count++
		}
	}
	if count != 1 {
		t.Errorf("SecretMounts: item %q appears %d times; want 1; mounts: %v", item, count, mounts)
	}
	if !slices.Contains(mounts, item) {
		t.Errorf("SecretMounts: item %q missing; mounts: %v", item, mounts)
	}
}
