package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"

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
}

func NewReloadServer(socketPath string, uid int, sup *DepSupervisor) *ReloadServer {
	return &ReloadServer{socketPath: socketPath, uid: uid, sup: sup}
}

func (r *ReloadServer) Run(ctx context.Context) error {
	_ = os.Remove(r.socketPath)
	ln, err := net.Listen("unix", r.socketPath)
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
		r.handle(ctx, conn)
	}
}

func (r *ReloadServer) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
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
	if err := r.sup.Reload(ctx, req.Dep, sec); err != nil {
		writeReloadResponse(conn, reloadResponse{Error: err.Error()})
		return
	}
	writeReloadResponse(conn, reloadResponse{OK: true})
}

func writeReloadResponse(conn net.Conn, resp reloadResponse) {
	_ = json.NewEncoder(conn).Encode(resp)
}
