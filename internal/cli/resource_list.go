package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/podman"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
)

var runCredentialList = credential.List

const resourceListUsage = "usage: sag resource list [--json]"

func resourceListNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag resource list", flag.ContinueOnError)
	fs.Bool("json", false, "output JSON")
	return fs
}

func resourceListRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, resourceListUsage)
		return ExitUsage
	}
	jsonOut := fs.Lookup("json").Value.String() == "true"

	cfg, release, err := buildCfgNoLockFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	runner, ok := cfg.Podman.(podman.Runner)
	if !ok {
		return fail(std, errors.New("internal: unexpected podman command type"))
	}

	awsBackend, err := loadAWSBackend(cfg.CfgDir)
	if err != nil {
		return fail(std, err)
	}

	opts := credential.ListOptions{
		SAGYaml:    filepath.Join(cfg.CfgDir, "sag.yaml"),
		CAPem:      filepath.Join(cfg.CfgDir, "ca.pem"),
		Backend:    secretpodman.New(runner),
		AWSBackend: awsBackend,
		Podman:     runner,
		Stderr:     std.Err,
		Instance:   cfg.ResolveInstance(),
	}

	entries, err := runCredentialList(context.Background(), opts)
	if err != nil {
		return fail(std, err)
	}

	if jsonOut {
		out, err := json.Marshal(map[string]any{
			"resources": entries,
		})
		if err != nil {
			return fail(std, err)
		}
		fmt.Fprintln(std.Out, string(out))
		return ExitOK
	}

	if len(entries) == 0 {
		fmt.Fprintln(std.Out, "no resources")
		return ExitOK
	}
	for i, e := range entries {
		if i > 0 {
			fmt.Fprintln(std.Out)
		}
		printResourceBlock(std.Out, e, false)
	}
	return ExitOK
}
