package credential

import (
	"slices"
	"testing"
)

func TestBuildCopyAWSArgsRunsResourceCopyAWS(t *testing.T) {
	got := buildCopyAWSArgs("sag-e2e", "old", "new", nil)
	want := []string{"exec", "sag-e2e", "sag", "resource", "copy-aws", "old", "new"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %v; want %v", got, want)
	}
}
