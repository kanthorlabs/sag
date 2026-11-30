package postgres

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/kanthorlabs/sag/internal/core"
)

const redactedValue = "<redacted>"

func connectFailure(err error, f dsnFields) *core.CheckFailure {
	detail := connectErrorDetail(err)
	failure := &core.CheckFailure{Stage: core.CheckStageDial, Detail: fmt.Sprintf("dial %s:%d: %s", f.host, f.port, detail)}

	var pgErr *pgconn.PgError
	var hostErr x509.HostnameError
	var authorityErr x509.UnknownAuthorityError
	var invalidErr x509.CertificateInvalidError
	var verifyErr *tls.CertificateVerificationError
	var netErr net.Error
	switch {
	case errors.As(err, &pgErr):
		failure = pgFailure(pgErr, f)
	case errors.As(err, &hostErr), errors.As(err, &authorityErr), errors.As(err, &invalidErr), errors.As(err, &verifyErr):
		failure = &core.CheckFailure{Stage: core.CheckStageTLS, Detail: fmt.Sprintf("tls %s:%d: %s", f.host, f.port, detail)}
	case strings.Contains(err.Error(), "server refused TLS connection"):
		failure = &core.CheckFailure{Stage: core.CheckStageTLS, Detail: fmt.Sprintf("tls %s:%d: the server does not accept TLS", f.host, f.port)}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		failure = &core.CheckFailure{Stage: core.CheckStageTimeout, Detail: fmt.Sprintf("timed out at %s:%d: %s", f.host, f.port, detail)}
	}
	failure.Detail = redactPassword(failure.Detail, f.password)
	return failure
}

func pgFailure(pgErr *pgconn.PgError, f dsnFields) *core.CheckFailure {
	switch pgErr.Code {
	case "28P01", "28000":
		return &core.CheckFailure{Stage: core.CheckStageAuthentication, SQLState: pgErr.Code, Detail: fmt.Sprintf("authentication failed for user %q (SQLSTATE %s)", f.user, pgErr.Code)}
	case "3D000":
		return &core.CheckFailure{Stage: core.CheckStageDatabase, SQLState: pgErr.Code, Detail: fmt.Sprintf("database %q not found (SQLSTATE %s)", f.database, pgErr.Code)}
	}
	return &core.CheckFailure{Stage: core.CheckStageServer, SQLState: pgErr.Code, Detail: fmt.Sprintf("server error (SQLSTATE %s): %s", pgErr.Code, pgErr.Message)}
}

func connectErrorDetail(err error) string {
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		if inner := connectErr.Unwrap(); inner != nil {
			return inner.Error()
		}
	}
	return err.Error()
}

func redactPassword(text, password string) string {
	if password == "" {
		return text
	}
	return strings.ReplaceAll(text, password, redactedValue)
}
