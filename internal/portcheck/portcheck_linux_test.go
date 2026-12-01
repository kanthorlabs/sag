//go:build linux

package portcheck

import (
	"context"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestCheckLinuxFreePort(t *testing.T) {
	h, err := Check(context.Background(), "", instance.Default())
	if err != nil {
		t.Fatal(err)
	}
	if h.Kind != HolderNone {
		t.Fatalf("Kind = %v; want HolderNone", h.Kind)
	}
}
