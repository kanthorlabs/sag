//go:build devxe2e

package devx_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func containerRunning(ctx context.Context) bool {
	r := dxh.NewRunner()
	out, err := r.Output(ctx, "podman", "container", "inspect", dxh.SuiteNames().Container(), "--format", "{{.State.Running}}")
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func healthzFailsOnce(ctx context.Context, caPath string) bool {
	pemBytes, err := os.ReadFile(caPath)
	if err != nil {
		return true
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return true
	}
	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool},
		},
		Timeout: 2 * time.Second,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dxh.SuiteNames().HealthzURL(), nil)
	if err != nil {
		return true
	}
	resp, err := client.Do(req)
	if err != nil {
		return true
	}
	resp.Body.Close()
	return resp.StatusCode != http.StatusOK
}
