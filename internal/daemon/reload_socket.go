package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type socketRequest struct {
	Op     string        `json:"op,omitempty"`
	Dep    string        `json:"dep,omitempty"`
	Secret string        `json:"secret,omitempty"`
	Check  *checkRequest `json:"check,omitempty"`
}

type socketResponse struct {
	OK           bool              `json:"ok"`
	Error        string            `json:"error,omitempty"`
	Dependencies []depstatus.Entry `json:"dependencies,omitempty"`
	Dependency   *depstatus.Entry  `json:"dependency,omitempty"`
	Stage        string            `json:"stage,omitempty"`
}

type reloadResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

var reloadTimeout = 60 * time.Second

type ReloadServer struct {
	socketPath string
	uid        int
	sup        *DepSupervisor
	scrubber   scrub.Scrubber
}

func NewReloadServer(socketPath string, uid int, sup *DepSupervisor, scrubber scrub.Scrubber) *ReloadServer {
	return &ReloadServer{socketPath: socketPath, uid: uid, sup: sup, scrubber: scrubber}
}

func (r *ReloadServer) Run(ctx context.Context) error {
	_ = os.Remove(r.socketPath)
	prev := syscall.Umask(0o077)
	ln, err := net.Listen("unix", r.socketPath)
	syscall.Umask(prev)
	if err != nil {
		return err
	}
	if r.uid >= 0 {
		_ = os.Lchown(r.socketPath, r.uid, -1)
	}
	if err := os.Chmod(r.socketPath, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return nil
		}
		go r.handle(ctx, conn)
	}
}

func (r *ReloadServer) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		writeSocketResponse(conn, socketResponse{Error: err.Error()})
		return
	}
	var req socketRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		writeSocketResponse(conn, socketResponse{Error: err.Error()})
		return
	}

	switch req.Op {
	case "status":
		r.handleStatus(conn)
	case "refresh":
		r.handleRefresh(ctx, conn, req.Dep)
	case "check":
		writeSocketResponse(conn, r.handleCheck(ctx, req.Check))
	default:
		r.handleReload(ctx, conn, req)
	}
}

func (r *ReloadServer) handleStatus(conn net.Conn) {
	entries := r.sup.Entries()
	writeSocketResponse(conn, socketResponse{OK: true, Dependencies: entries})
}

func (r *ReloadServer) handleRefresh(ctx context.Context, conn net.Conn, dep string) {
	entry, err := r.sup.Refresh(ctx, dep)
	if err != nil {
		writeSocketResponse(conn, socketResponse{Error: err.Error()})
		return
	}
	writeSocketResponse(conn, socketResponse{OK: true, Dependency: &entry})
}

func (r *ReloadServer) handleReload(ctx context.Context, conn net.Conn, req socketRequest) {
	raw, err := base64.StdEncoding.DecodeString(req.Secret)
	if err != nil {
		writeSocketResponse(conn, socketResponse{Error: err.Error()})
		return
	}
	var sec awssso.SSOSecret
	if err := json.Unmarshal(raw, &sec); err != nil {
		writeSocketResponse(conn, socketResponse{Error: err.Error()})
		return
	}
	if sec.AccessToken != "" {
		r.scrubber.Add(secret.NewCredential(req.Dep+"-reload-access", []byte(sec.AccessToken)))
	}
	if sec.RefreshToken != "" {
		r.scrubber.Add(secret.NewCredential(req.Dep+"-reload-refresh", []byte(sec.RefreshToken)))
	}
	if sec.ClientSecret != "" {
		r.scrubber.Add(secret.NewCredential(req.Dep+"-reload-client-secret", []byte(sec.ClientSecret)))
	}
	reloadCtx, cancel := context.WithTimeout(ctx, reloadTimeout)
	defer cancel()
	if err := r.sup.Reload(reloadCtx, req.Dep, sec); err != nil {
		writeSocketResponse(conn, socketResponse{Error: err.Error()})
		return
	}
	writeSocketResponse(conn, socketResponse{OK: true})
}

func writeSocketResponse(conn net.Conn, resp socketResponse) {
	_ = json.NewEncoder(conn).Encode(resp)
}

func writeReloadResponse(conn net.Conn, resp reloadResponse) {
	_ = json.NewEncoder(conn).Encode(resp)
}
