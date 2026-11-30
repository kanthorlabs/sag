package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"time"
)

func depStatus(_ []string, std IO) int {
	req, err := json.Marshal(struct {
		Op string `json:"op"`
	}{"status"})
	if err != nil {
		return fail(std, err)
	}
	conn, err := net.DialTimeout("unix", reloadSocket, 10*time.Second)
	if err != nil {
		return fail(std, err)
	}
	defer conn.Close()
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return fail(std, err)
	}
	var raw json.RawMessage
	if err := json.NewDecoder(conn).Decode(&raw); err != nil {
		return fail(std, err)
	}
	fmt.Fprintf(std.Out, "%s\n", raw)
	var check struct {
		OK bool `json:"ok"`
	}
	_ = json.Unmarshal(raw, &check)
	if !check.OK {
		return ExitFailure
	}
	return ExitOK
}
