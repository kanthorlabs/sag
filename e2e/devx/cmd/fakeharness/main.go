package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const claudeSagStatus = "Status: ✔ Connected"

type callRecord struct {
	Argv       []string          `json:"argv"`
	Env        map[string]string `json:"env"`
	Dir        string            `json:"dir"`
	DirEntries []string          `json:"dir_entries"`
}

func main() {
	os.Exit(run(os.Stdout, os.Stderr, os.Args))
}

func run(stdout, stderr io.Writer, argv []string) int {
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintf(stderr, "fakeharness: %v\n", err)
		return 1
	}
	recordCall(dir, argv[1:])
	name := filepath.Base(argv[0])
	switch name {
	case "claude":
		return runClaude(stdout, stderr, dir, argv[1:])
	case "pi":
		return runPi(stdout, stderr, dir, argv[1:])
	case "podman":
		return runPodman(stdout, stderr, argv[1:])
	default:
		fmt.Fprintf(stderr, "fakeharness: unknown harness name %q\n", name)
		return 1
	}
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

func recordCall(dir string, args []string) {
	wd, _ := os.Getwd()
	env := make(map[string]string)
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			env[k] = v
		}
	}
	var dirEntries []string
	if entries, err := os.ReadDir(wd); err == nil {
		for _, e := range entries {
			dirEntries = append(dirEntries, e.Name())
		}
	}
	rec := callRecord{Argv: args, Env: env, Dir: wd, DirEntries: dirEntries}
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

func suitePort(dir string) string {
	if data, err := os.ReadFile(filepath.Join(dir, "suite_port")); err == nil {
		if p := strings.TrimSpace(string(data)); p != "" {
			return p
		}
	}
	return "8443"
}

func suiteMCPKey(dir string) string {
	if data, err := os.ReadFile(filepath.Join(dir, "suite_mcp_key")); err == nil {
		if k := strings.TrimSpace(string(data)); k != "" {
			return k
		}
	}
	return "sag"
}

func runClaude(stdout, stderr io.Writer, dir string, args []string) int {
	if len(args) == 3 && args[0] == "mcp" && args[1] == "get" {
		status := claudeSagStatus
		if data, err := os.ReadFile(filepath.Join(dir, "claude_sag_status")); err == nil {
			trimmed := strings.TrimSpace(string(data))
			if trimmed != "" {
				status = trimmed
			}
		}
		fmt.Fprintf(stdout, "%s:\n  Scope: User config (available in all your projects)\n  %s\n  Type: http\n  URL: https://localhost:%s/mcp\n", args[2], status, suitePort(dir))
		return 0
	}
	fmt.Fprintf(stderr, "fakeharness claude: unknown command %v\n", args)
	return 1
}

func runPodman(stdout, stderr io.Writer, args []string) int {
	realPath := ""
	for _, candidate := range []string{"/opt/podman/bin/podman", "/opt/homebrew/bin/podman"} {
		if _, err := os.Stat(candidate); err == nil {
			realPath = candidate
			break
		}
	}
	if realPath == "" {
		fmt.Fprintf(stderr, "fakeharness podman: real podman not found\n")
		return 1
	}
	cmd := exec.Command(realPath, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = os.Environ()
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}

func runPi(stdout, stderr io.Writer, dir string, args []string) int {
	if len(args) == 3 && args[0] == "mcp" && args[1] == "list" && args[2] == "--json" {
		state := "connected"
		if data, err := os.ReadFile(filepath.Join(dir, "pi_sag_state")); err == nil {
			trimmed := strings.TrimSpace(string(data))
			if trimmed != "" {
				state = trimmed
			}
		}
		result := map[string]any{
			"servers": []map[string]string{
				{"name": suiteMCPKey(dir), "state": state},
			},
		}
		data, _ := json.Marshal(result)
		fmt.Fprintln(stdout, string(data))
		if state != "connected" {
			return 1
		}
		return 0
	}
	fmt.Fprintf(stderr, "fakeharness pi: unknown command %v\n", args)
	return 1
}
