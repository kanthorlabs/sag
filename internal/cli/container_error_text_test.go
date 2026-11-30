package cli

import "testing"

func TestContainerErrorTextDropsRepeatedPrefix(t *testing.T) {
	got := containerErrorText("sag: credential check: database \"appdb\" not found (SQLSTATE 3D000)\n")
	want := "credential check: database \"appdb\" not found (SQLSTATE 3D000)"
	if got != want {
		t.Fatalf("containerErrorText = %q; want %q", got, want)
	}
}
