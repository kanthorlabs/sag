package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type reloadRequest struct {
	Dep    string `json:"dep"`
	Secret string `json:"secret"`
}

type reloadResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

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
		writeReloadResponse(conn, reloadResponse{Error: err.Error()})
		return
	}
	var req reloadRequest
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		writeReloadResponse(conn, reloadResponse{Error: err.Error()})
		return
	}
	raw, err := base64.StdEncoding.DecodeString(req.Secret)
	if err != nil {
		writeReloadResponse(conn, reloadResponse{Error: err.Error()})
		return
	}
	var sec awssso.SSOSecret
	if err := json.Unmarshal(raw, &sec); err != nil {
		writeReloadResponse(conn, reloadResponse{Error: err.Error()})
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
	if err := r.sup.Reload(ctx, req.Dep, sec); err != nil {
		writeReloadResponse(conn, reloadResponse{Error: err.Error()})
		return
	}
	writeReloadResponse(conn, reloadResponse{OK: true})
}

func writeReloadResponse(conn net.Conn, resp reloadResponse) {
	_ = json.NewEncoder(conn).Encode(resp)
}
