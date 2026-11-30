package postgres

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret"
)

const checkTestPassword = "fake-pw-7f3a"

func checkTestDSN(host string, port int) secret.Credential {
	return secret.NewCredential("test", []byte(fmt.Sprintf("postgres://reader:%s@%s:%d/appdb", checkTestPassword, host, port)))
}

func requireStage(t *testing.T, err error, stage string) *core.CheckFailure {
	t.Helper()
	var failure *core.CheckFailure
	if !errors.As(err, &failure) {
		t.Fatalf("error %v is not a CheckFailure", err)
	}
	if failure.Stage != stage {
		t.Fatalf("stage = %q; want %q (detail %q)", failure.Stage, stage, failure.Detail)
	}
	if strings.Contains(err.Error(), checkTestPassword) {
		t.Fatal("error text holds the password")
	}
	return failure
}

func listenFakePostgres(t *testing.T, serve func(net.Conn)) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				startup := make([]byte, 8)
				if _, err := io.ReadFull(conn, startup); err != nil {
					return
				}
				serve(conn)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func selfSignedServerCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "fake-postgres"},
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func checkTestConfig(mode core.TLSMode) core.ResourceConfig {
	return core.ResourceConfig{Kind: "postgres", TLS: mode, PoolSize: 1, ConnectTimeout: 3 * time.Second}
}

func TestCheckCredentialReportsDialStage(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	err = Adapter{}.CheckCredential(context.Background(), checkTestConfig(core.TLSDisable), checkTestDSN("127.0.0.1", port))
	failure := requireStage(t, err, core.CheckStageDial)
	if !strings.Contains(failure.Detail, fmt.Sprintf("127.0.0.1:%d", port)) {
		t.Fatalf("detail %q does not name the address", failure.Detail)
	}
}

func TestCheckCredentialReportsServerWithoutTLS(t *testing.T) {
	port := listenFakePostgres(t, func(conn net.Conn) { conn.Write([]byte("N")) })
	err := Adapter{}.CheckCredential(context.Background(), checkTestConfig(core.TLSInsecureSkipVerify), checkTestDSN("127.0.0.1", port))
	failure := requireStage(t, err, core.CheckStageTLS)
	if !strings.Contains(failure.Detail, "does not accept TLS") {
		t.Fatalf("detail %q does not say that the server refuses TLS", failure.Detail)
	}
}

func TestCheckCredentialReportsUntrustedCertificate(t *testing.T) {
	cert := selfSignedServerCert(t)
	port := listenFakePostgres(t, func(conn net.Conn) {
		if _, err := conn.Write([]byte("S")); err != nil {
			return
		}
		srv := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
		_ = srv.Handshake()
	})
	err := Adapter{}.CheckCredential(context.Background(), checkTestConfig(core.TLSVerifyFull), checkTestDSN("localhost", port))
	failure := requireStage(t, err, core.CheckStageTLS)
	if !strings.Contains(failure.Detail, "x509") {
		t.Fatalf("detail %q does not hold the certificate cause", failure.Detail)
	}
}

func TestConnectFailureStages(t *testing.T) {
	f := dsnFields{host: "db.example.com", port: 5432, database: "appdb", user: "reader", password: checkTestPassword}
	cases := []struct {
		name     string
		err      error
		stage    string
		sqlState string
		contains string
	}{
		{"wrong password", fmt.Errorf("server error: %w", &pgconn.PgError{Code: "28P01"}), core.CheckStageAuthentication, "28P01", `user "reader"`},
		{"pg_hba refusal", fmt.Errorf("server error: %w", &pgconn.PgError{Code: "28000"}), core.CheckStageAuthentication, "28000", `user "reader"`},
		{"missing database", fmt.Errorf("server error: %w", &pgconn.PgError{Code: "3D000"}), core.CheckStageDatabase, "3D000", `database "appdb"`},
		{"other server error", fmt.Errorf("server error: %w", &pgconn.PgError{Code: "53300", Message: "too many connections"}), core.CheckStageServer, "53300", "too many connections"},
		{"deadline", fmt.Errorf("dial error: %w", context.DeadlineExceeded), core.CheckStageTimeout, "", "db.example.com:5432"},
		{"hostname mismatch", fmt.Errorf("tls error: %w", x509.HostnameError{Certificate: &x509.Certificate{}, Host: "db.example.com"}), core.CheckStageTLS, "", "x509"},
		{"dial cause holds password", errors.New("dial error: tunnel rejected " + checkTestPassword), core.CheckStageDial, "", "<redacted>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			failure := connectFailure(c.err, f)
			if failure.Stage != c.stage || failure.SQLState != c.sqlState {
				t.Fatalf("stage, sqlstate = %q, %q; want %q, %q", failure.Stage, failure.SQLState, c.stage, c.sqlState)
			}
			if !strings.Contains(failure.Detail, c.contains) {
				t.Fatalf("detail %q does not contain %q", failure.Detail, c.contains)
			}
			if strings.Contains(failure.Error(), checkTestPassword) {
				t.Fatal("error text holds the password")
			}
		})
	}
}
