//go:build devxe2e

package devx_test

import (
	"context"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func deleteViaStartTTY(t *testing.T, ctx context.Context, name string) (int, *dxh.TTY) {
	t.Helper()
	bin, err := dxh.TestBinary()
	if err != nil {
		t.Fatalf("deleteViaStartTTY: TestBinary: %v", err)
	}
	groupDir := t.TempDir()
	binDir := t.TempDir()
	tty, err := dxh.StartTTY(ctx, groupDir, binDir, bin, "credential", "delete", name)
	if err != nil {
		t.Fatalf("deleteViaStartTTY: StartTTY: %v", err)
	}
	if err := tty.Expect(ctx, "type the resource name"); err != nil {
		t.Fatalf("deleteViaStartTTY: expect prompt: %v\noutput: %s", err, tty.RawOutput())
	}
	if err := tty.Send(name + "\n"); err != nil {
		t.Fatalf("deleteViaStartTTY: send name: %v", err)
	}
	code, err := tty.Wait(ctx)
	if err != nil {
		t.Fatalf("deleteViaStartTTY: wait: %v", err)
	}
	return code, tty
}
