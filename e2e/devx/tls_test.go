//go:build devxe2e

package devx_test

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
)

func serverCert(t *testing.T, cfgDir string) *x509.Certificate {
	t.Helper()
	caPEM, err := os.ReadFile(filepath.Join(cfgDir, "ca.pem"))
	if err != nil {
		t.Fatalf("DXAC50: read ca.pem: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	conn, err := tls.Dial("tcp", dxh.SuiteNames().TCPForward(), &tls.Config{
		RootCAs:    pool,
		ServerName: "localhost",
	})
	if err != nil {
		t.Fatalf("DXAC50: tls dial %s: %v", dxh.SuiteNames().TCPForward(), err)
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0]
}
