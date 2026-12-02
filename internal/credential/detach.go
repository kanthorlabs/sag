package credential

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

type DetachOptions struct {
	CfgDir  string
	BinPath string
	Starter func(cmd *exec.Cmd) error
}

func DetachRefresh(opts DetachOptions) error {
	exe := opts.BinPath
	if exe == "" {
		var err error
		exe, err = os.Executable()
		if err != nil {
			return err
		}
	}

	logDir := filepath.Join(opts.CfgDir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return err
	}

	logFile, err := os.OpenFile(
		filepath.Join(logDir, "credential-refresh.log"),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY,
		0o600,
	)
	if err != nil {
		return err
	}
	defer logFile.Close()

	devNull, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer devNull.Close()

	cmd := exec.Command(exe, "credential", "refresh", "--expired", "--quiet")
	cmd.Stdin = devNull
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	start := opts.Starter
	if start == nil {
		start = func(c *exec.Cmd) error { return c.Start() }
	}
	return start(cmd)
}
