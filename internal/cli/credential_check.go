package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"time"
)

const checkUsage = "usage: sag credential check --kind <kind> --tls <mode> [--via <dep>] [--name <resource>]"

const checkResponseTimeout = 60 * time.Second

var errCheckInvalidInput = errors.New("credential check: invalid input")

type checkStdinInput struct {
	Value string  `json:"value"`
	TLSCA *string `json:"tls_ca"`
}

type checkSocketBody struct {
	Name  string `json:"name,omitempty"`
	Kind  string `json:"kind"`
	TLS   string `json:"tls"`
	TLSCA string `json:"tls_ca,omitempty"`
	Value string `json:"value"`
	Via   string `json:"via,omitempty"`
}

type checkSocketRequest struct {
	Op    string          `json:"op"`
	Check checkSocketBody `json:"check"`
}

type checkSocketResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Stage string `json:"stage,omitempty"`
}

func credentialCheck(args []string, std IO) int {
	fs := flag.NewFlagSet("credential check", flag.ContinueOnError)
	fs.SetOutput(std.Err)
	kind := fs.String("kind", "", "")
	tls := fs.String("tls", "", "")
	via := fs.String("via", "", "")
	name := fs.String("name", "", "")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *kind == "" || *tls == "" {
		fmt.Fprintln(std.Err, checkUsage)
		return ExitUsage
	}

	var input checkStdinInput
	if err := json.NewDecoder(std.In).Decode(&input); err != nil {
		return fail(std, errCheckInvalidInput)
	}
	body := checkSocketBody{Name: *name, Kind: *kind, TLS: *tls, Value: input.Value, Via: *via}
	if input.TLSCA != nil {
		body.TLSCA = *input.TLSCA
	}

	resp, err := sendCheckRequest(checkSocketRequest{Op: "check", Check: body})
	if err != nil {
		return fail(std, fmt.Errorf("credential check: daemon socket: %w", err))
	}
	if !resp.OK {
		fmt.Fprintf(std.Err, "sag: %s\n", resp.Error)
		return ExitFailure
	}
	return ExitOK
}

func sendCheckRequest(req checkSocketRequest) (checkSocketResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return checkSocketResponse{}, err
	}
	conn, err := net.DialTimeout("unix", reloadSocket, 10*time.Second)
	if err != nil {
		return checkSocketResponse{}, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(checkResponseTimeout)); err != nil {
		return checkSocketResponse{}, err
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return checkSocketResponse{}, err
	}
	var resp checkSocketResponse
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return checkSocketResponse{}, err
	}
	return resp, nil
}
