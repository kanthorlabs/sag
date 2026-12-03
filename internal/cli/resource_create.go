package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/secret"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const resourceCreateUsage = "usage: sag resource create <name> --kind <kind> [--backend podman|aws-sm | --group <name> [--existing-key <key>]] [--agent <sub>]... [--description <text>] [--tls disable|verify-full|insecure-skip-verify] [--tls-ca <path>] [--via <dep>] [--stdin] [--accept-failed-check]"

func resourceCreateNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag resource create", flag.ContinueOnError)
	fs.String("kind", "", "resource kind")
	fs.String("backend", "", "secret backend: podman or aws-sm")
	fs.String("group", "", "group name from storage.groups")
	fs.String("existing-key", "", "key in a read-only group (no value read)")
	fs.Var(new(multiFlag), "agent", "agent sub (repeatable)")
	fs.String("description", "", "human-readable description")
	fs.String("tls", string(core.TLSVerifyFull), "TLS mode: disable|verify-full|insecure-skip-verify")
	fs.String("tls-ca", "", "path to PEM CA certificate")
	fs.String("via", "", "dependency name to route through")
	fs.Bool("stdin", false, "read credential value from standard input")
	fs.Bool("accept-failed-check", false, "continue even if credential check fails")
	return fs
}

func resourceCreateRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, resourceCreateUsage)
		return ExitUsage
	}
	name := positionals[0]
	kind := fs.Lookup("kind").Value.String()
	if kind == "" {
		fmt.Fprintln(std.Err, "sag: resource create: --kind is required")
		fmt.Fprintln(std.Err, resourceCreateUsage)
		return ExitUsage
	}
	if kind == "aws-ssm" {
		fmt.Fprintln(std.Err, "sag: resource create: kind aws-ssm is a dependency kind; run sag dependency create")
		fmt.Fprintln(std.Err, resourceCreateUsage)
		return ExitUsage
	}
	return resourceCreateFromFlags(fs, name, std)
}

func resourceCreateFromFlags(fs *flag.FlagSet, name string, std IO) int {
	kind := fs.Lookup("kind").Value.String()
	backend := fs.Lookup("backend").Value.String()
	group := fs.Lookup("group").Value.String()
	existingKey := fs.Lookup("existing-key").Value.String()
	agents := []string(*fs.Lookup("agent").Value.(*multiFlag))
	description := fs.Lookup("description").Value.String()
	tlsStr := fs.Lookup("tls").Value.String()
	tlsCAPath := fs.Lookup("tls-ca").Value.String()
	via := fs.Lookup("via").Value.String()
	stdin := fs.Lookup("stdin").Value.String() == "true"
	acceptFailedCheck := fs.Lookup("accept-failed-check").Value.String() == "true"

	backendExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "backend" {
			backendExplicit = true
		}
	})

	if group != "" && backend != "" {
		fmt.Fprintln(std.Err, "sag: resource create: --group and --backend are mutually exclusive")
		return ExitUsage
	}
	if backend == "" {
		backend = backendFlagPodman
	}
	switch backend {
	case backendFlagPodman:
		backend = secret.BackendPodman
	case secret.BackendAWSSM:
	default:
		fmt.Fprintf(std.Err, "sag: resource create: --backend %q is not valid; use %s or %s\n", backend, backendFlagPodman, secret.BackendAWSSM)
		return ExitUsage
	}

	var tlsMode core.TLSMode
	switch tlsStr {
	case string(core.TLSDisable):
		tlsMode = core.TLSDisable
	case string(core.TLSVerifyFull):
		tlsMode = core.TLSVerifyFull
	case string(core.TLSInsecureSkipVerify):
		tlsMode = core.TLSInsecureSkipVerify
	default:
		fmt.Fprintf(std.Err, "sag: resource create: --tls %q is not valid; use disable, verify-full or insecure-skip-verify\n", tlsStr)
		return ExitUsage
	}

	var tlsCAPem []byte
	if tlsCAPath != "" {
		data, err := os.ReadFile(tlsCAPath)
		if err != nil {
			fmt.Fprintf(std.Err, "sag: resource create: --tls-ca: %v\n", err)
			return ExitUsage
		}
		tlsCAPem = data
	}

	opts := credential.CreateOptions{
		Name:              name,
		Kind:              kind,
		Backend:           backend,
		BackendExplicit:   backendExplicit,
		Group:             group,
		ExistingKey:       existingKey,
		Agents:            agents,
		Description:       description,
		TLS:               tlsMode,
		TLSCAPem:          tlsCAPem,
		Via:               via,
		Stdin:             stdin,
		AcceptFailedCheck: acceptFailedCheck,
	}

	cfg, release, err := buildCfgFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, errors.New("internal: unexpected podman command type"))
	}

	podmanBackend := secretpodman.New(runner)

	if opts.Group == "" && !opts.BackendExplicit {
		sagCfg, err := loadSAGConfig(cfg.CfgDir)
		if err == nil && sagCfg.Storage.DefaultGroup != "" {
			opts.Group = sagCfg.Storage.DefaultGroup
		}
	}

	var storage secret.SecureStorage
	if opts.Group != "" {
		sagCfg, err := loadSAGConfig(cfg.CfgDir)
		if err != nil {
			return fail(std, err)
		}
		g, ok := sagCfg.Storage.Groups[opts.Group]
		if !ok {
			fmt.Fprintf(std.Err, "sag: group %s not found in storage.groups\n", opts.Group)
			return ExitFailure
		}
		if !g.Writable && opts.ExistingKey == "" {
			fmt.Fprintf(std.Err, "sag: resource create: group %s is read-only; use --existing-key <key>\n", opts.Group)
			return ExitFailure
		}
		if g.Writable && opts.ExistingKey != "" {
			fmt.Fprintln(std.Err, "sag: resource create: --existing-key needs a read-only group")
			return ExitFailure
		}
		opts.GroupItem = g.Item
		opts.GroupBackend = g.Backend
		opts.GroupWritable = g.Writable
		if g.Backend == "podman" {
			opts.GroupStorage = secretpodman.NewGroup(runner)
			storage = podmanBackend
		} else {
			awsSt, awsErr := credential.BackendFor(sagCfg, secret.BackendAWSSM)
			opts.StorageErr = awsErr
			if awsErr == nil {
				if gs, ok2 := awsSt.(secret.GroupStorage); ok2 {
					opts.GroupStorage = gs
				}
				storage = awsSt
			}
		}
	} else if opts.Backend == secret.BackendAWSSM {
		sagCfg, err := loadSAGConfig(cfg.CfgDir)
		if err != nil {
			return fail(std, err)
		}
		storage, opts.StorageErr = credential.BackendFor(sagCfg, secret.BackendAWSSM)
	} else {
		opts.Backend = secret.BackendPodman
		storage = podmanBackend
	}

	opts.Storage = storage
	opts.CfgDir = cfg.CfgDir
	opts.KindLookup = func(k string) (core.CredentialKind, bool) {
		a, ok := core.Lookup(k)
		if !ok {
			return nil, false
		}
		ck, ok := a.(core.CredentialKind)
		return ck, ok
	}
	names := cfg.ResolveInstance()
	opts.Instance = names
	opts.CheckCred = func(ctx context.Context, kind string, tls core.TLSMode, cred secret.Credential, caPem []byte, via string) error {
		payload, err := buildCheckPayload(cred, tls, caPem)
		if err != nil {
			return err
		}
		execArgs := []string{"exec", "-i", names.Container(), "sag", "resource", "check", "--kind", kind, "--tls", string(tls), "--name", opts.Name}
		if via != "" {
			execArgs = append(execArgs, "--via", via)
		}
		_, err = runner.Run(ctx, strings.NewReader(string(payload)), execArgs...)
		if err != nil {
			var re *podman.RunError
			if errors.As(err, &re) && re.Stderr != "" {
				return errors.New(containerErrorText(re.Stderr))
			}
			return err
		}
		return nil
	}
	opts.ContainerRun = func(ctx context.Context) (bool, error) {
		out, err := runner.Run(ctx, nil, "container", "inspect", "--format", "{{.State.Running}}", names.Container())
		if err != nil {
			return false, nil
		}
		return strings.TrimSpace(string(out)) == "true", nil
	}
	opts.ServiceStart = func(ctx context.Context, out io.Writer) error {
		return startFn(ctx, cfg, stepline.New(out))
	}
	opts.OpenTTY = openTTY
	opts.StdinReader = std.In
	opts.IsStdinTerm = std.IsTerminal(std.In)
	opts.Out = std.Out
	opts.Err = std.Err

	err = credential.Create(context.Background(), opts)
	if err == nil {
		return ExitOK
	}
	if errors.Is(err, prompt.ErrNoTerminal) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	return fail(std, err)
}
