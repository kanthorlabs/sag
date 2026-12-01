package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type callRecord struct {
	Argv []string          `json:"argv"`
	Env  map[string]string `json:"env"`
	Dir  string            `json:"dir"`
}

func main() {
	real := findPodman()
	if real == "" {
		fmt.Fprintln(os.Stderr, "podmanshim: real podman not found")
		os.Exit(1)
	}
	recordCall(os.Args[1:])
	if err := syscall.Exec(real, append([]string{real}, os.Args[1:]...), os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "podmanshim: exec:", err)
		os.Exit(1)
	}
}

func findPodman() string {
	for _, candidate := range []string{"/opt/podman/bin/podman", "/opt/homebrew/bin/podman", "/usr/bin/podman", "/usr/local/bin/podman"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func stateDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	target, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	return filepath.Dir(target), nil
}

func recordCall(args []string) {
	dir, err := stateDir()
	if err != nil {
		return
	}
	wd, _ := os.Getwd()
	env := make(map[string]string)
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			env[k] = v
		}
	}
	rec := callRecord{Argv: args, Env: env, Dir: wd}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "stub_records.json"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
