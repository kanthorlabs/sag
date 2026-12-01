package cli

import (
	"testing"

	"github.com/kanthorlabs/sag/internal/podman"
)

func TestContainerExecErrorUsesStdoutWhenStderrEmpty(t *testing.T) {
	err := containerExecError(&podman.RunError{ExitCode: 1, Stdout: "fail resource db: connect refused"})
	if err == nil || err.Error() != "fail resource db: connect refused" {
		t.Fatalf("error = %v; want the stdout reason", err)
	}
	err = containerExecError(&podman.RunError{ExitCode: 1, Stderr: "sag: bad config", Stdout: "ignored"})
	if err == nil || err.Error() != "bad config" {
		t.Fatalf("error = %v; want the stderr reason", err)
	}
	if containerExecError(nil) != nil {
		t.Fatal("containerExecError(nil) != nil")
	}
}
