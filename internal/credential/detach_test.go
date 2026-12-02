package credential

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDetachRefreshStartsChildAndReturns(t *testing.T) {
	dir := t.TempDir()
	var started *exec.Cmd
	opts := DetachOptions{
		CfgDir:  dir,
		BinPath: "/usr/bin/true",
		Starter: func(cmd *exec.Cmd) error {
			started = cmd
			return nil
		},
	}
	if err := DetachRefresh(opts); err != nil {
		t.Fatalf("DetachRefresh: %v", err)
	}
	if started == nil {
		t.Fatal("Starter was not called")
	}
	wantArgs := []string{"credential", "refresh", "--expired", "--quiet"}
	if len(started.Args) != len(wantArgs)+1 {
		t.Fatalf("child args = %v; want %v appended to binary", started.Args, wantArgs)
	}
	for i, want := range wantArgs {
		if started.Args[i+1] != want {
			t.Errorf("child arg[%d] = %q; want %q", i+1, started.Args[i+1], want)
		}
	}
	logPath := filepath.Join(dir, "logs", "credential-refresh.log")
	if started.Stdout == nil {
		t.Error("child stdout must not be nil (must be log file)")
	}
	if started.Stderr == nil {
		t.Error("child stderr must not be nil (must be log file)")
	}
	if started.Stdin == nil {
		t.Error("child stdin must not be nil (must be /dev/null)")
	}
	_ = logPath
}

func TestDetachRefreshCreatesLogDir(t *testing.T) {
	dir := t.TempDir()
	opts := DetachOptions{
		CfgDir:  dir,
		BinPath: "/usr/bin/true",
		Starter: func(cmd *exec.Cmd) error { return nil },
	}
	if err := DetachRefresh(opts); err != nil {
		t.Fatalf("DetachRefresh: %v", err)
	}
	logDir := filepath.Join(dir, "logs")
	if info, err := os.Stat(logDir); err != nil || !info.IsDir() {
		t.Errorf("logs dir not created: %v", err)
	}
}
