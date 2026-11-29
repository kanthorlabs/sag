//go:build devxe2e

package devx_test

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
)

func serverCert(t *testing.T, cfgDir string) *x509.Certificate {
	t.Helper()
	caPEM, err := os.ReadFile(filepath.Join(cfgDir, "ca.pem"))
	if err != nil {
		t.Fatalf("DXAC50: read ca.pem: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	conn, err := tls.Dial("tcp", "127.0.0.1:8443", &tls.Config{
		RootCAs:    pool,
		ServerName: "localhost",
	})
	if err != nil {
		t.Fatalf("DXAC50: tls dial 127.0.0.1:8443: %v", err)
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0]
}
