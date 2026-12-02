package dxh

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/kanthorlabs/sag/internal/instance"
)

const SuiteInstanceName = "sag-e2e"

var (
	suiteNamesMu sync.Mutex
	suiteNames   = instance.Default()
)

func SetSuiteNames(n instance.Names) {
	suiteNamesMu.Lock()
	defer suiteNamesMu.Unlock()
	suiteNames = n
}

func SuiteNames() instance.Names {
	suiteNamesMu.Lock()
	defer suiteNamesMu.Unlock()
	return suiteNames
}

func FindFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("find free port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port, nil
}

func StripInstanceHeader(output string) string {
	n := SuiteNames()
	if n.IsDefault() {
		return output
	}
	prefix := "instance " + n.Name + " ("
	idx := strings.Index(output, "\n")
	if idx < 0 {
		return output
	}
	first := output[:idx]
	if strings.HasPrefix(first, prefix) {
		return output[idx+1:]
	}
	return output
}

func WriteSuiteConfig(cfgDir string, names instance.Names) error {
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return fmt.Errorf("write suite config: mkdir: %w", err)
	}
	content := "version: 1\n" +
		"server:\n" +
		"  listen: 0.0.0.0:8443\n" +
		"  tls_cert: secret:" + names.TLSCertSecret() + "\n" +
		"  tls_key: secret:" + names.TLSKeySecret() + "\n" +
		"auth:\n" +
		"  version: 1\n" +
		"  token_lifetime: 8760h\n" +
		"resources: {}\n" +
		"instance:\n" +
		"  name: " + names.Name + "\n" +
		"  port: " + strconv.Itoa(names.Port) + "\n"
	if names.Image != "" {
		content += "  image: " + names.Image + "\n"
	}
	p := filepath.Join(cfgDir, "sag.yaml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write suite config: %w", err)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		return fmt.Errorf("write suite config: chmod: %w", err)
	}
	return nil
}
