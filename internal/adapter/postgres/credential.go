package postgres

import (
	"context"
	"net"

	"github.com/jackc/pgx/v5"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/sql"
)

var (
	errCheckEngine  = &core.CheckFailure{Stage: core.CheckStageServer, Detail: "engine is not PostgreSQL"}
	errCheckVersion = &core.CheckFailure{Stage: core.CheckStageServer, Detail: "version is not supported"}
)

var _ core.CredentialKind = Adapter{}

func (Adapter) CredentialPrompt() string {
	return "PostgreSQL DSN"
}

func (Adapter) ValidateCredential(cred secret.Credential) (core.CredentialNotes, error) {
	f, err := parseDSN(string(cred.Reveal()))
	if err != nil {
		return core.CredentialNotes{}, err
	}
	return core.CredentialNotes{LoopbackHost: isLoopbackHost(f.host), Host: f.host}, nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (Adapter) CheckCredential(ctx context.Context, cfg core.ResourceConfig, cred secret.Credential) error {
	if cfg.PoolSize < 1 {
		cfg.PoolSize = 1
	}
	f, err := parseDSN(string(cred.Reveal()))
	if err != nil {
		return err
	}
	cc, err := connConfig(cfg, cred)
	if err != nil {
		return &core.CheckFailure{Stage: core.CheckStageTLS, Detail: redactPassword(err.Error(), f.password)}
	}
	pgxConn, err := pgx.ConnectConfig(ctx, cc)
	if err != nil {
		return connectFailure(err, f)
	}
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	defer pgxConn.Close(closeCtx)
	return credentialCheckServer(ctx, &conn{pc: pgxConn})
}

func catalogQueryFailure(err error) *core.CheckFailure {
	return &core.CheckFailure{Stage: core.CheckStageServer, Detail: "catalog query failed: " + err.Error()}
}

func credentialCheckServer(ctx context.Context, r sql.CatalogReader) error {
	if err := pinSearchPath(ctx, r); err != nil {
		return catalogQueryFailure(err)
	}
	engine, version, err := checkServer(ctx, r)
	if err != nil {
		return catalogQueryFailure(err)
	}
	if !engine.Passed {
		return errCheckEngine
	}
	if !version.Passed {
		return errCheckVersion
	}
	return nil
}
