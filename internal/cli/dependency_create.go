package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const dependencyCreateUsage = "usage: sag dependency create <name> --kind aws-ssm --target <id> --region <region> --profile <profile> [--document <doc>] [--accept-failed-check]"

func dependencyCreateNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag dependency create", flag.ContinueOnError)
	fs.String("kind", "", "dependency kind")
	fs.String("target", "", "EC2 instance ID of the bastion")
	fs.String("region", "", "AWS region")
	fs.String("profile", "", "named AWS profile")
	fs.String("document", "", "SSM document name")
	fs.Bool("accept-failed-check", false, "continue even if credential check fails")
	return fs
}

func dependencyCreateRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, dependencyCreateUsage)
		return ExitUsage
	}
	name := positionals[0]
	kind := fs.Lookup("kind").Value.String()
	if kind == "" {
		fmt.Fprintln(std.Err, "sag: dependency create: --kind is required")
		fmt.Fprintln(std.Err, dependencyCreateUsage)
		return ExitUsage
	}
	if kind != "aws-ssm" {
		fmt.Fprintf(std.Err, "sag: dependency create: unknown dependency kind %s\n", kind)
		fmt.Fprintln(std.Err, dependencyCreateUsage)
		return ExitUsage
	}
	return dependencyCreateFromFlags(fs, name, std)
}

func dependencyCreateFromFlags(fs *flag.FlagSet, name string, std IO) int {
	target := fs.Lookup("target").Value.String()
	region := fs.Lookup("region").Value.String()
	profile := fs.Lookup("profile").Value.String()
	document := fs.Lookup("document").Value.String()
	acceptFailedCheck := fs.Lookup("accept-failed-check").Value.String() == "true"

	if target == "" || region == "" {
		fmt.Fprintln(std.Err, "sag: dependency create --kind aws-ssm: --target, --region, and --profile are required")
		return ExitUsage
	}
	if profile == "" {
		homeDir, _ := userHomeDir()
		configPath := filepath.Join(homeDir, ".aws", "config")
		ssoProfiles, _ := awssso.ListSSOProfiles(configPath)
		fmt.Fprintf(std.Err, "sag: aws profile not found: (empty); available profiles: %s\n", strings.Join(ssoProfiles, ", "))
		return ExitFailure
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

	home, err := userHomeDir()
	if err != nil {
		return fail(std, err)
	}

	opts := credential.CreateDepOptions{
		Name:              name,
		Target:            target,
		Region:            region,
		Profile:           profile,
		Document:          document,
		AcceptFailedCheck: acceptFailedCheck,
		CfgDir:            cfg.CfgDir,
		HomeDir:           home,
		OpenTTY:           openTTY,
		Backend:           secretpodman.New(runner),
		RunSSOLogin: func(ctx context.Context, p string, t *os.File) error {
			return runSSOLogin(ctx, p, t)
		},
		CheckCredentials: func(ctx context.Context, s awssso.SSOSecret) error {
			return nil
		},
		ContainerRun: func(ctx context.Context) (bool, error) {
			out, err := runner.Run(ctx, nil, "container", "inspect", "--format", "{{.State.Running}}", cfg.ResolveInstance().Container())
			if err != nil {
				return false, nil
			}
			return strings.TrimSpace(string(out)) == "true", nil
		},
		ServiceStart: func(ctx context.Context, out io.Writer) error {
			return startFn(ctx, cfg, stepline.New(out))
		},
		Out: std.Out,
		Err: std.Err,
	}

	if err := credential.CreateDep(context.Background(), opts); err != nil {
		return fail(std, err)
	}
	return ExitOK
}
