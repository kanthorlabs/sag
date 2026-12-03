package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret"
)

const (
	checkConnectTimeout = 10 * time.Second
	checkTotalTimeout   = 30 * time.Second
)

var errCheckInvalidRequest = errors.New("credential check: invalid request")

type checkRequest struct {
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind"`
	TLS   string `json:"tls"`
	TLSCA string `json:"tls_ca,omitempty"`
	Value string `json:"value"`
	Via   string `json:"via,omitempty"`
}

var runCredentialCheck = func(ctx context.Context, cfg core.ResourceConfig, cred secret.Credential) error {
	a, ok := core.Lookup(cfg.Kind)
	if !ok {
		return &core.CheckFailure{Stage: core.CheckStageServer, Detail: fmt.Sprintf("unknown kind %q", cfg.Kind)}
	}
	ck, ok := a.(core.CredentialKind)
	if !ok {
		return &core.CheckFailure{Stage: core.CheckStageServer, Detail: fmt.Sprintf("kind %q does not support a credential check", cfg.Kind)}
	}
	return ck.CheckCredential(ctx, cfg, cred)
}

func (r *ReloadServer) handleCheck(ctx context.Context, req *checkRequest) socketResponse {
	if req == nil || req.Kind == "" || req.TLS == "" || req.Value == "" {
		return socketResponse{Error: errCheckInvalidRequest.Error()}
	}
	cred := secret.NewCredential("credential-check", []byte(req.Value))
	r.scrubber.Add(cred)

	began := time.Now()
	err := r.runCheck(ctx, req, cred)
	stage, sqlState := checkStage(err)
	text := ""
	if err != nil {
		text = r.scrubber.Error(err).Error()
	}
	r.logCheck(req, stage, sqlState, text, time.Since(began))
	if err != nil {
		return socketResponse{Error: text, Stage: stage}
	}
	return socketResponse{OK: true}
}

func (r *ReloadServer) runCheck(ctx context.Context, req *checkRequest, cred secret.Credential) error {
	cfg := core.ResourceConfig{
		Name:           req.Name,
		Kind:           req.Kind,
		TLS:            core.TLSMode(req.TLS),
		PoolSize:       1,
		ConnectTimeout: checkConnectTimeout,
	}
	if req.TLSCA != "" {
		cfg.TLSCA = []byte(req.TLSCA)
	}
	if req.Via != "" {
		if err := r.dependencyReadyForCheck(req.Via); err != nil {
			return err
		}
		via := req.Via
		cfg.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return r.sup.DialContext(via, ctx, network, addr)
		}
	}
	checkCtx, cancel := context.WithTimeout(ctx, checkTotalTimeout)
	defer cancel()
	return runCredentialCheck(checkCtx, cfg, cred)
}

func (r *ReloadServer) dependencyReadyForCheck(name string) error {
	for _, entry := range r.sup.Entries() {
		if entry.Name != name {
			continue
		}
		if r.sup.IsReady(name) {
			return nil
		}
		return &core.CheckFailure{Stage: core.CheckStageDependency, Detail: fmt.Sprintf("dependency %s is %s; run sag dependency refresh --expired or wait for ready", name, entry.State)}
	}
	return &core.CheckFailure{Stage: core.CheckStageDependency, Detail: fmt.Sprintf("dependency %s is not running in SAG; restart SAG with sag service stop and sag service start", name)}
}

func checkStage(err error) (string, string) {
	if err == nil {
		return "", ""
	}
	var failure *core.CheckFailure
	if errors.As(err, &failure) {
		return failure.Stage, failure.SQLState
	}
	return core.CheckStageServer, ""
}

func (r *ReloadServer) logCheck(req *checkRequest, stage, sqlState, text string, took time.Duration) {
	attrs := []any{
		"resource", req.Name,
		"kind", req.Kind,
		"tls", req.TLS,
		"via", req.Via,
		"duration_ms", took.Milliseconds(),
	}
	if text == "" {
		r.sup.log.Info("credential check passed", attrs...)
		return
	}
	attrs = append(attrs, "stage", stage, "sqlstate", sqlState, "error", text)
	r.sup.log.Warn("credential check failed", attrs...)
}
