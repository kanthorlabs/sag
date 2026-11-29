package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/daemon"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

const checkUsage = "usage: sag credential check --kind <kind> --tls <mode>"

const checkConnectTimeout = 10 * time.Second

const checkDepReadyTimeout = 30 * time.Second

var (
	errCheckUnknownKind  = errors.New("credential check: unknown kind")
	errCheckNotCredKind  = errors.New("credential check: kind does not support credential check")
	errCheckInvalidInput = errors.New("credential check: invalid input")
)

var runCredentialCheck = func(ctx context.Context, cfg core.ResourceConfig, cred secret.Credential) error {
	a, ok := core.Lookup(cfg.Kind)
	if !ok {
		return errCheckUnknownKind
	}
	ck, ok := a.(core.CredentialKind)
	if !ok {
		return errCheckNotCredKind
	}
	return ck.CheckCredential(ctx, cfg, cred)
}

type checkStdinInput struct {
	Value string  `json:"value"`
	TLSCA *string `json:"tls_ca"`
}

func credentialCheck(args []string, std IO) int {
	fs := flag.NewFlagSet("credential check", flag.ContinueOnError)
	fs.SetOutput(std.Err)
	kind := fs.String("kind", "", "")
	tls := fs.String("tls", "", "")
	via := fs.String("via", "", "")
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

	var caBytes []byte
	if input.TLSCA != nil && *input.TLSCA != "" {
		caBytes = []byte(*input.TLSCA)
	}
	cfg := core.ResourceConfig{
		Kind:           *kind,
		TLS:            core.TLSMode(*tls),
		TLSCA:          caBytes,
		PoolSize:       1,
		ConnectTimeout: checkConnectTimeout,
	}

	if *via != "" {
		dial, shutdown, err := startCheckDep(*via)
		if err != nil {
			return fail(std, err)
		}
		defer shutdown()
		cfg.Dial = dial
	}

	cred := secret.NewCredential("check", []byte(input.Value))

	if err := runCredentialCheck(context.Background(), cfg, cred); err != nil {
		return fail(std, err)
	}
	return ExitOK
}

func startCheckDep(depName string) (func(context.Context, string, string) (net.Conn, error), func(), error) {
	cfg, err := config.Load(paths.Config)
	if err != nil {
		return nil, nil, fmt.Errorf("dependency %s: load config: %w", depName, err)
	}
	d, ok := cfg.Dependencies[depName]
	if !ok {
		return nil, nil, fmt.Errorf("dependency %s: not found", depName)
	}
	factory, ok := core.LookupDep(d.Kind)
	if !ok {
		return nil, nil, fmt.Errorf("dependency %s: unknown kind %s", depName, d.Kind)
	}
	dcfg := core.DependencyConfig{
		"name":     depName,
		"target":   d.Target,
		"region":   d.Region,
		"profile":  d.Profile,
		"document": d.Document,
	}
	if d.Kind == "aws-ssm" {
		secName := "sag-dep-" + depName + ".sso"
		creds, loadErr := secret.Load(paths.Secrets, paths.SecretUID, []string{secName})
		if loadErr != nil {
			return nil, nil, fmt.Errorf("dependency %s: load secret: %w", depName, loadErr)
		}
		cred, ok := creds[secName]
		if !ok {
			return nil, nil, fmt.Errorf("dependency %s: secret %s not mounted", depName, secName)
		}
		var ssoSec awssso.SSOSecret
		if err := json.Unmarshal(cred.Reveal(), &ssoSec); err != nil {
			return nil, nil, fmt.Errorf("dependency %s: parse secret: %w", depName, err)
		}
		dcfg["ssoSecret"] = ssoSec
	}
	dep, err := factory.Open(dcfg, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("dependency %s: open failed: %w", depName, err)
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	sup := daemon.NewDepSupervisor(log)
	sup.Add(depName, dep)
	depCtx, depCancel := context.WithCancel(context.Background())
	readyCh := make(chan struct{}, 1)
	sup.Start(depCtx, depName, func() { readyCh <- struct{}{} }, nil)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), checkDepReadyTimeout)
	defer waitCancel()
	select {
	case <-readyCh:
	case <-waitCtx.Done():
		sup.Shutdown(depCancel)
		return nil, nil, fmt.Errorf("dependency %s: failed to start in time", depName)
	}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return sup.DialContext(depName, ctx, network, addr)
	}
	shutdown := func() {
		sup.Shutdown(depCancel)
	}
	return dial, shutdown, nil
}
