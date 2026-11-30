package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"time"
)

var reloadSocket = "/var/lib/sag/reload.sock"

type reloadRequest struct {
	Dep    string `json:"dep"`
	Secret string `json:"secret"`
}

type reloadResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func depReload(args []string, std IO) int {
	if len(args) < 1 {
		fmt.Fprintln(std.Err, "usage: sag dep reload <dep>")
		return ExitUsage
	}
	name := args[0]
	raw, err := io.ReadAll(std.In)
	if err != nil {
		return fail(std, err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	req := reloadRequest{Dep: name, Secret: encoded}
	payload, err := json.Marshal(req)
	if err != nil {
		return fail(std, err)
	}
	conn, err := net.DialTimeout("unix", reloadSocket, 10*time.Second)
	if err != nil {
		return fail(std, err)
	}
	defer conn.Close()
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return fail(std, err)
	}
	var resp reloadResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return fail(std, err)
	}
	if !resp.OK {
		fmt.Fprintln(std.Err, "sag: reload failed:", resp.Error)
		return ExitFailure
	}
	return ExitOK
}
