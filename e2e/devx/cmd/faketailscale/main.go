package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	os.Exit(run(os.Stdout, os.Stderr, os.Args[1:]))
}

func run(stdout, stderr io.Writer, args []string) int {
	dir, err := stateDir()
	if err != nil {
		fmt.Fprintf(stderr, "faketailscale: %v\n", err)
		return 1
	}
	recordArgs(dir, args)
	return dispatch(stdout, stderr, dir, args)
}

func stateDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(exe), nil
}

func recordArgs(dir string, args []string) {
	line := strings.Join(args, " ") + "\n"
	f, err := os.OpenFile(filepath.Join(dir, "ts_args"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

func dispatch(stdout, stderr io.Writer, dir string, args []string) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, "faketailscale: no command\n")
		return 1
	}
	switch args[0] {
	case "ip":
		return handleIP(stdout, dir, args[1:])
	case "serve":
		return handleServe(stdout, stderr, dir, args[1:])
	case "debug":
		return handleDebug(stdout, stderr, dir, args[1:])
	case "set":
		return handleSet(stderr, dir, args[1:])
	default:
		fmt.Fprintf(stderr, "faketailscale: unknown command: %s\n", args[0])
		return 1
	}
}

func handleIP(stdout io.Writer, dir string, args []string) int {
	if len(args) < 1 || args[0] != "-4" {
		return 1
	}
	data, err := os.ReadFile(filepath.Join(dir, "ts_ip4"))
	if err != nil || strings.TrimSpace(string(data)) == "exit:1" {
		return 1
	}
	fmt.Fprintln(stdout, strings.TrimSpace(string(data)))
	return 0
}

func handleServe(stdout, stderr io.Writer, dir string, args []string) int {
	if len(args) >= 2 && args[0] == "status" && args[1] == "--json" {
		return handleServeStatus(stdout, dir)
	}
	if isServeRule(args) {
		return handleServeApply(stderr, dir, args[2])
	}
	fmt.Fprintf(stderr, "faketailscale: unknown serve args: %v\n", args)
	return 1
}

func isServeRule(args []string) bool {
	return len(args) == 4 &&
		args[0] == "--bg" &&
		args[1] == "--tcp" &&
		args[3] == "tcp://127.0.0.1:"+args[2]
}

type tcpEntry struct {
	TCPForward string `json:"TCPForward"`
}

type serveStatus struct {
	TCP         map[string]tcpEntry `json:"TCP,omitempty"`
	AllowFunnel map[string]bool     `json:"AllowFunnel,omitempty"`
}

func handleServeStatus(stdout io.Writer, dir string) int {
	var status serveStatus
	if data, err := os.ReadFile(filepath.Join(dir, "ts_serve_status")); err == nil && len(data) > 0 {
		_ = json.Unmarshal(data, &status)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "ts_rule")); err == nil {
		port := strings.TrimSpace(string(data))
		if port == "" {
			port = "8443"
		}
		if status.TCP == nil {
			status.TCP = map[string]tcpEntry{}
		}
		status.TCP[port] = tcpEntry{TCPForward: "127.0.0.1:" + port}
	}
	out, _ := json.Marshal(status)
	fmt.Fprintln(stdout, string(out))
	return 0
}

func handleServeApply(stderr io.Writer, dir string, port string) int {
	if err := os.WriteFile(filepath.Join(dir, "ts_rule"), []byte(port+"\n"), 0o600); err != nil {
		fmt.Fprintf(stderr, "faketailscale: write ts_rule: %v\n", err)
		return 1
	}
	return 0
}

func handleDebug(stdout, stderr io.Writer, dir string, args []string) int {
	if len(args) < 1 || args[0] != "prefs" {
		fmt.Fprintf(stderr, "faketailscale: unknown debug args: %v\n", args)
		return 1
	}
	data, err := os.ReadFile(filepath.Join(dir, "ts_prefs"))
	if err != nil {
		fmt.Fprintln(stdout, `{"OperatorUser":""}`)
		return 0
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		fmt.Fprintln(stdout, `{"OperatorUser":""}`)
		return 0
	}
	fmt.Fprintln(stdout, content)
	return 0
}

func handleSet(stderr io.Writer, dir string, args []string) int {
	for _, arg := range args {
		if strings.HasPrefix(arg, "--operator=") {
			user := strings.TrimPrefix(arg, "--operator=")
			prefs := `{"OperatorUser":"` + user + `"}`
			if err := os.WriteFile(filepath.Join(dir, "ts_prefs"), []byte(prefs), 0o600); err != nil {
				fmt.Fprintf(stderr, "faketailscale: write ts_prefs: %v\n", err)
				return 1
			}
			return 0
		}
	}
	fmt.Fprintf(stderr, "faketailscale: set: unknown args: %v\n", args)
	return 1
}
