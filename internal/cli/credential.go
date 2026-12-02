package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/hoststate"
	sagimage "github.com/kanthorlabs/sag/internal/image"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
	secretpodman "github.com/kanthorlabs/sag/internal/secret/podman"
	"github.com/kanthorlabs/sag/internal/service"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const backendFlagPodman = "podman"

const credentialCreateResourceUsage = "usage: sag credential create <name> --kind <kind> [--backend podman|aws-sm | --group <name> [--existing-key <key>]] [--agent <sub>]... [--description <text>] [--tls disable|verify-full|insecure-skip-verify] [--tls-ca <path>] [--via <dep>] [--stdin] [--accept-failed-check]"
const credentialCreateDepUsage = "usage: sag credential create <name> --kind aws-ssm --target <id> --region <region> --profile <profile> [--document <doc>] [--accept-failed-check]"

var (
	runCredentialList    = credential.List
	runCredentialInspect = credential.Inspect
	runListDeps          = credential.ListDeps
	buildCfgNoLockFn     = defaultBuildCfgNoLock
	openTTY              = func() (*os.File, error) {
		return os.OpenFile("/dev/tty", os.O_RDWR, 0)
	}
	userHomeDir = os.UserHomeDir
)

var fetchDepStatesFn func(ctx context.Context, runner podman.Runner, stderr io.Writer, names instance.Names) map[string]string = fetchDepStates

func defaultBuildCfgNoLock() (service.Config, func(), error) {
	p, err := hoststate.ResolvePaths()
	if err != nil {
		return service.Config{}, noop, err
	}
	answers, err := hoststate.LoadAnswers(p)
	if err != nil {
		return service.Config{}, noop, err
	}
	podmanPath, err := hoststate.FindPodman(answers.PodmanPath)
	if err != nil {
		return service.Config{}, noop, err
	}
	home, err := userHomeDir()
	if err != nil {
		return service.Config{}, noop, err
	}
	binPath, err := os.Executable()
	if err != nil {
		return service.Config{}, noop, err
	}
	imageRef, _ := sagimage.Reference()
	return service.Config{
		Podman:  podman.Runner{Path: podmanPath},
		CfgDir:  p.Cfg,
		UID:     strconv.Itoa(os.Getuid()),
		Home:    home,
		BinPath: binPath,
		Image:   imageRef,
	}, noop, nil
}

func loadSAGConfig(cfgDir string) (*config.Config, error) {
	path := filepath.Join(cfgDir, "sag.yaml")
	cfg, err := config.Load(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &config.Config{Resources: map[string]config.Resource{}}, nil
		}
		return nil, err
	}
	return cfg, nil
}

func loadAWSBackend(cfgDir string) (secret.SecureStorage, error) {
	sagCfg, err := loadSAGConfig(cfgDir)
	if err != nil {
		return nil, err
	}
	if sagCfg.Storage.AWS.Region == "" {
		return nil, nil
	}
	return credential.BackendFor(sagCfg, secret.BackendAWSSM)
}

func credentialCreateNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag credential create", flag.ContinueOnError)
	fs.String("kind", "", "credential kind")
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
	fs.String("target", "", "EC2 instance ID of the bastion")
	fs.String("region", "", "AWS region")
	fs.String("profile", "", "named AWS profile")
	fs.String("document", "", "SSM document name")
	return fs
}

func credentialCreateRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, credentialCreateResourceUsage)
		fmt.Fprintln(std.Err, credentialCreateDepUsage)
		return ExitUsage
	}
	name := positionals[0]
	kind := fs.Lookup("kind").Value.String()
	if kind == "" {
		fmt.Fprintln(std.Err, "sag: credential create: --kind is required")
		fmt.Fprintln(std.Err, credentialCreateResourceUsage)
		fmt.Fprintln(std.Err, credentialCreateDepUsage)
		return ExitUsage
	}
	if kind == "aws-ssm" {
		return credentialCreateDepFromFlags(fs, name, std)
	}
	return credentialCreateResourceFromFlags(fs, name, std)
}

func credentialCreateResourceFromFlags(fs *flag.FlagSet, name string, std IO) int {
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
		fmt.Fprintln(std.Err, "sag: credential create: --group and --backend are mutually exclusive")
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
		fmt.Fprintf(std.Err, "sag: credential create: --backend %q is not valid; use %s or %s\n", backend, backendFlagPodman, secret.BackendAWSSM)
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
		fmt.Fprintf(std.Err, "sag: credential create: --tls %q is not valid; use disable, verify-full or insecure-skip-verify\n", tlsStr)
		return ExitUsage
	}

	var tlsCAPem []byte
	if tlsCAPath != "" {
		data, err := os.ReadFile(tlsCAPath)
		if err != nil {
			fmt.Fprintf(std.Err, "sag: credential create: --tls-ca: %v\n", err)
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
			fmt.Fprintf(std.Err, "sag: credential create: group %s is read-only; use --existing-key <key>\n", opts.Group)
			return ExitFailure
		}
		if g.Writable && opts.ExistingKey != "" {
			fmt.Fprintln(std.Err, "sag: credential create: --existing-key needs a read-only group")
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
		execArgs := []string{"exec", "-i", names.Container(), "sag", "credential", "check", "--kind", kind, "--tls", string(tls), "--name", opts.Name}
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

func containerErrorText(stderr string) string {
	return strings.TrimPrefix(strings.TrimSpace(stderr), "sag: ")
}

type checkPayload struct {
	Value string  `json:"value"`
	TLSCA *string `json:"tls_ca"`
}

func buildCheckPayload(cred secret.Credential, _ core.TLSMode, caPem []byte) ([]byte, error) {
	p := checkPayload{
		Value: string(cred.Reveal()),
	}
	if len(caPem) > 0 {
		s := string(caPem)
		p.TLSCA = &s
	}
	return json.Marshal(p)
}

const credentialListUsage = "usage: sag credential list [--json]"

func credentialListNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag credential list", flag.ContinueOnError)
	fs.Bool("json", false, "output JSON")
	return fs
}

func credentialListRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, credentialListUsage)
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

	podmanBackend := secretpodman.New(runner)

	opts := credential.ListOptions{
		SAGYaml:    filepath.Join(cfg.CfgDir, "sag.yaml"),
		CAPem:      filepath.Join(cfg.CfgDir, "ca.pem"),
		Backend:    podmanBackend,
		AWSBackend: awsBackend,
		Podman:     runner,
		Stderr:     std.Err,
		Instance:   cfg.ResolveInstance(),
	}

	entries, err := runCredentialList(context.Background(), opts)
	if err != nil {
		return fail(std, err)
	}

	depOpts := credential.ListDepsOptions{
		SAGYaml: filepath.Join(cfg.CfgDir, "sag.yaml"),
		Backend: podmanBackend,
	}
	deps, err := runListDeps(context.Background(), depOpts)
	if err != nil {
		return fail(std, err)
	}

	if len(deps) > 0 {
		states := fetchDepStatesFn(context.Background(), runner, std.Err, cfg.ResolveInstance())
		for i, d := range deps {
			if s, ok := states[d.Name]; ok {
				deps[i].State = s
			}
		}
	}

	if jsonOut {
		out, err := json.Marshal(map[string]any{
			"credentials":  entries,
			"dependencies": deps,
		})
		if err != nil {
			return fail(std, err)
		}
		fmt.Fprintln(std.Out, string(out))
		return ExitOK
	}

	if len(entries) == 0 && len(deps) == 0 {
		fmt.Fprintln(std.Out, "no credentials")
		return ExitOK
	}
	for i, e := range entries {
		if i > 0 {
			fmt.Fprintln(std.Out)
		}
		printResourceBlock(std.Out, e, false)
	}
	if len(deps) > 0 {
		if len(entries) > 0 {
			fmt.Fprintln(std.Out)
		}
		printDepSection(std.Out, deps)
	}
	return ExitOK
}

const credentialInspectUsage = "usage: sag credential inspect <name> [--json]"

func credentialInspectNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag credential inspect", flag.ContinueOnError)
	fs.Bool("json", false, "output JSON")
	return fs
}

func credentialInspectRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, credentialInspectUsage)
		return ExitUsage
	}
	name := positionals[0]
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

	opts := credential.InspectOptions{
		SAGYaml:    filepath.Join(cfg.CfgDir, "sag.yaml"),
		Backend:    secretpodman.New(runner),
		AWSBackend: awsBackend,
		Podman:     runner,
		Stderr:     std.Err,
		Instance:   cfg.ResolveInstance(),
	}

	entry, err := runCredentialInspect(context.Background(), name, opts)
	if err != nil {
		if errors.Is(err, credential.ErrResourceNotFound) {
			depEntry, depErr := lookupDepEntry(context.Background(), name, cfg.CfgDir, secretpodman.New(runner), runner, std.Err, cfg.ResolveInstance())
			if depErr != nil {
				fmt.Fprintf(std.Err, "sag: resource %s not found\n", name)
				return ExitFailure
			}
			if jsonOut {
				out, merr := json.Marshal(depEntry)
				if merr != nil {
					return fail(std, merr)
				}
				fmt.Fprintln(std.Out, string(out))
				return ExitOK
			}
			printDepInspect(std.Out, depEntry)
			return ExitOK
		}
		return fail(std, err)
	}

	if jsonOut {
		out, err := json.Marshal(entry)
		if err != nil {
			return fail(std, err)
		}
		fmt.Fprintln(std.Out, string(out))
		return ExitOK
	}

	printResourceBlock(std.Out, entry, true)
	return ExitOK
}

func printResourceBlock(w io.Writer, e credential.Entry, showContainerRunning bool) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	agents := strings.Join(e.Agents, ",")
	if agents == "" {
		agents = "-"
	}
	fmt.Fprintf(tw, "name:\t%s\n", e.Name)
	fmt.Fprintf(tw, "kind:\t%s\n", e.Kind)
	fmt.Fprintf(tw, "description:\t%s\n", e.Description)
	fmt.Fprintf(tw, "tls:\t%s\n", e.TLS)
	fmt.Fprintf(tw, "agents:\t%s\n", agents)
	if showContainerRunning && e.ContainerRunning != nil {
		fmt.Fprintf(tw, "container_running:\t%v\n", *e.ContainerRunning)
	}
	tw.Flush()

	if len(e.Secrets) > 0 {
		fmt.Fprintln(w)
		stw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(stw, "NAME\tBACKEND\tROLE\tEXISTS\tOWNED\tMOUNTED\tCREATED")
		for _, s := range e.Secrets {
			fmt.Fprintf(stw, "%s\t%s\t%s\t%s\t%v\t%s\t%s\n",
				s.Name, s.Backend, s.Role,
				nullBoolStr(s.Exists), s.Owned, nullBoolStr(s.Mounted), nullTimeStr(s.CreatedAt))
		}
		stw.Flush()
	}
}

func fetchDepStates(ctx context.Context, runner podman.Runner, stderr io.Writer, names instance.Names) map[string]string {
	statusCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := runner.Run(statusCtx, nil, "container", "inspect", "--format", "{{.State.Running}}", names.Container())
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		stepline.New(stderr).Line(stepline.StatusWarn, "dep-status", "unreachable; dependency state unknown")
		return nil
	}
	out, err = runner.Exec(statusCtx, nil, names.Container(), "sag", "dep", "status", "--json")
	if err != nil {
		stepline.New(stderr).Line(stepline.StatusWarn, "dep-status", "unreachable; dependency state unknown")
		return nil
	}
	var result credential.DaemonStatusResult
	if err := json.Unmarshal(bytes.TrimSpace(out), &result); err != nil {
		stepline.New(stderr).Line(stepline.StatusWarn, "dep-status", "unreachable; dependency state unknown")
		return nil
	}
	states := make(map[string]string, len(result.Dependencies))
	for _, d := range result.Dependencies {
		states[d.Name] = d.State
	}
	return states
}

func lookupDepEntry(ctx context.Context, name, cfgDir string, backend secret.SecureStorage, runner podman.Runner, stderr io.Writer, names instance.Names) (credential.DepEntry, error) {
	depOpts := credential.ListDepsOptions{
		SAGYaml:  filepath.Join(cfgDir, "sag.yaml"),
		Backend:  backend,
		Instance: names,
	}
	deps, err := runListDeps(ctx, depOpts)
	if err != nil {
		return credential.DepEntry{}, err
	}
	for _, d := range deps {
		if d.Name == name {
			states := fetchDepStatesFn(ctx, runner, stderr, names)
			if s, ok := states[name]; ok {
				d.State = s
			}
			return d, nil
		}
	}
	return credential.DepEntry{}, errors.New("not found")
}

func printDepSection(w io.Writer, deps []credential.DepEntry) {
	fmt.Fprintln(w, "dependencies")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tREGION\tPROFILE\tSTATE\tUSED-BY\tSECRET-EXISTS")
	for _, d := range deps {
		usedBy := strings.Join(d.UsedBy, ",")
		if usedBy == "" {
			usedBy = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			d.Name, d.Kind, d.Region, d.Profile, d.State, usedBy, nullBoolStr(d.Secret.Exists))
	}
	tw.Flush()
}

func printDepInspect(w io.Writer, d credential.DepEntry) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	usedBy := strings.Join(d.UsedBy, ",")
	if usedBy == "" {
		usedBy = "-"
	}
	fmt.Fprintf(tw, "name:\t%s\n", d.Name)
	fmt.Fprintf(tw, "kind:\t%s\n", d.Kind)
	fmt.Fprintf(tw, "region:\t%s\n", d.Region)
	fmt.Fprintf(tw, "profile:\t%s\n", d.Profile)
	fmt.Fprintf(tw, "state:\t%s\n", d.State)
	fmt.Fprintf(tw, "used_by:\t%s\n", usedBy)
	tw.Flush()

	fmt.Fprintln(w)
	stw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(stw, "NAME\tBACKEND\tEXISTS\tCREATED")
	sec := d.Secret
	fmt.Fprintf(stw, "%s\t%s\t%s\t%s\n",
		sec.Name, sec.Backend, nullBoolStr(sec.Exists), nullTimeStr(sec.CreatedAt))
	stw.Flush()
}

func nullBoolStr(b *bool) string {
	if b == nil {
		return "-"
	}
	if *b {
		return "true"
	}
	return "false"
}

func nullTimeStr(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

const credentialDeleteUsage = "usage: sag credential delete <name>"

func credentialDeleteRun(_ *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 1 {
		fmt.Fprintln(std.Err, credentialDeleteUsage)
		return ExitUsage
	}
	name := positionals[0]

	tty, err := openTTY()
	if err != nil {
		fmt.Fprintf(std.Err, "sag: open /dev/tty: %v\n", err)
		return ExitRefusal
	}
	defer tty.Close()

	cfg, release, err := buildCfgFn()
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

	podmanBackend := secretpodman.New(runner)

	sagCfgForDep, loadErr := loadSAGConfig(cfg.CfgDir)
	if loadErr == nil {
		if _, isDep := sagCfgForDep.Dependencies[name]; isDep {
			depOpts := credential.DeleteDepOptions{
				CfgDir:   cfg.CfgDir,
				Backend:  podmanBackend,
				Instance: cfg.ResolveInstance(),
				Out:      std.Out,
				Err:      std.Err,
			}
			err = credential.DeleteDependency(context.Background(), name, tty, depOpts)
			if err == nil {
				return ExitOK
			}
			if errors.Is(err, credential.ErrDeleteWrongName) {
				fmt.Fprintf(std.Err, "sag: %v\n", err)
				return ExitRefusal
			}
			return fail(std, err)
		}
	}

	groupStorages := map[string]secret.GroupStorage{}
	if sagCfgForDep != nil {
		for gname, g := range sagCfgForDep.Storage.Groups {
			if g.Backend == "podman" {
				groupStorages[gname] = secretpodman.NewGroup(runner)
			} else if awsBackend != nil {
				if gs, ok := awsBackend.(secret.GroupStorage); ok {
					groupStorages[gname] = gs
				}
			}
		}
	}

	opts := credential.DeleteOptions{
		CfgDir:        cfg.CfgDir,
		Backend:       podmanBackend,
		AWSBackend:    awsBackend,
		GroupStorages: groupStorages,
		Podman:        cfg.Podman,
		ServiceStart: func(ctx context.Context, out io.Writer) error {
			return startFn(ctx, cfg, stepline.New(out))
		},
		Out:   std.Out,
		Err:   std.Err,
		Image: cfg.Image,
	}

	err = credential.Delete(context.Background(), name, tty, opts)
	if err == nil {
		return ExitOK
	}
	if errors.Is(err, credential.ErrDeleteWrongName) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	if errors.Is(err, prompt.ErrNoTerminal) {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	return fail(std, err)
}

const credentialLoginUsage = "usage: sag credential login aws/<profile> -- <argv>..."

func credentialLoginNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag credential login", flag.ContinueOnError)
	fs.Bool("default", false, "restore the default login command")
	fs.Bool("has-separator", false, "")
	return fs
}

func credentialLoginDispatch(tc treeCmd, args []string, std IO) int {
	hasSep := false
	sepIdx := -1
	for i, a := range args {
		if a == "--" {
			hasSep = true
			sepIdx = i
			break
		}
	}

	flagArgs := args
	var afterSep []string
	if hasSep {
		flagArgs = args[:sepIdx]
		afterSep = args[sepIdx+1:]
	}

	fs := tc.newFlags()
	fs.SetOutput(io.Discard)
	positionals, err := parseInterspersed(fs, flagArgs)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			renderHelp(tc, std.Out)
			return ExitOK
		}
		fmt.Fprintln(std.Err, synopsisLine(tc))
		return ExitUsage
	}

	if hasSep {
		_ = fs.Set("has-separator", "true")
	}
	positionals = append(positionals, afterSep...)
	return tc.run(fs, positionals, std)
}

func credentialLoginRun(fs *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) == 0 {
		fmt.Fprintln(std.Err, credentialLoginUsage)
		return ExitUsage
	}
	key := positionals[0]
	useDefault := fs.Lookup("default").Value.String() == "true"
	hasSep := fs.Lookup("has-separator").Value.String() == "true"

	if useDefault {
		cfg, release, err := buildCfgFn()
		if err != nil {
			return fail(std, err)
		}
		defer release()
		if err := credential.RemoveLogin(context.Background(), key, cfg.CfgDir); err != nil {
			return fail(std, err)
		}
		fmt.Fprintf(std.Out, "ok login %s default\n", key)
		return ExitOK
	}

	if !hasSep {
		fmt.Fprintln(std.Err, credentialLoginUsage)
		return ExitUsage
	}

	argv := positionals[1:]
	if len(argv) == 0 {
		fmt.Fprintln(std.Err, credentialLoginUsage)
		return ExitUsage
	}

	cfg, release, err := buildCfgFn()
	if err != nil {
		return fail(std, err)
	}
	defer release()

	if err := credential.RegisterLogin(context.Background(), key, argv, cfg.CfgDir); err != nil {
		return fail(std, err)
	}
	fmt.Fprintf(std.Out, "ok login %s\n", key)
	return ExitOK
}

func credentialRefreshNewFlags() *flag.FlagSet {
	fs := flag.NewFlagSet("sag credential refresh", flag.ContinueOnError)
	fs.Bool("expired", false, "refresh all expired tokens")
	fs.Bool("quiet", false, "suppress stdout output")
	fs.Bool("detach", false, "detach the refresh process")
	return fs
}

func credentialRefreshRun(fs *flag.FlagSet, positionals []string, std IO) int {
	expired := fs.Lookup("expired").Value.String() == "true"
	quiet := fs.Lookup("quiet").Value.String() == "true"
	detach := fs.Lookup("detach").Value.String() == "true"

	if !expired && len(positionals) == 0 {
		fmt.Fprintln(std.Err, "usage: sag credential refresh <dep>")
		fmt.Fprintln(std.Err, "       sag credential refresh --expired [--quiet] [--detach]")
		if quiet {
			return ExitFailure
		}
		return ExitUsage
	}

	if expired && detach {
		cfg, release, err := buildCfgNoLockFn()
		if err != nil {
			return fail(std, err)
		}
		release()
		if err := credential.DetachRefresh(credential.DetachOptions{CfgDir: cfg.CfgDir}); err != nil {
			return fail(std, err)
		}
		return ExitOK
	}

	build := buildCfgFn
	if expired {
		build = buildCfgNoLockFn
	}
	cfg, release, err := build()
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

	var tty *os.File
	ttyFile, ttyErr := openTTY()
	if ttyErr == nil {
		tty = ttyFile
		defer tty.Close()
	}

	if expired {
		sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		expiredOpts := credential.RefreshExpiredOptions{
			CfgDir:         cfg.CfgDir,
			HomeDir:        home,
			Backend:        secretpodman.New(runner),
			Quiet:          quiet,
			DepReloadFn:    makeDepReloadFn(runner, cfg.ResolveInstance()),
			DaemonStatusFn: makeDaemonStatusFn(runner, cfg.ResolveInstance()),
			Instance:       cfg.ResolveInstance(),
			Out:            std.Out,
			Err:            std.Err,
		}
		err = credential.RefreshExpired(sigCtx, tty, expiredOpts)
		code := ExitOK
		if err != nil {
			msg := err.Error()
			if len(msg) >= 6 && msg[:6] == "refuse" {
				fmt.Fprintf(std.Err, "sag: %v\n", err)
				code = ExitRefusal
			} else {
				code = fail(std, err)
			}
		}
		return code
	}

	name := positionals[0]
	opts := credential.RefreshDepOptions{
		CfgDir:  cfg.CfgDir,
		HomeDir: home,
		Backend: secretpodman.New(runner),
		RunSSOLogin: func(ctx context.Context, profile string, t *os.File) error {
			return runSSOLogin(ctx, profile, t)
		},
		DepReloadFn: makeDepReloadFn(runner, cfg.ResolveInstance()),
		Instance:    cfg.ResolveInstance(),
		Out:         std.Out,
		Err:         std.Err,
	}

	err = credential.RefreshDependency(context.Background(), name, tty, opts)
	if err == nil {
		return ExitOK
	}
	msg := err.Error()
	if len(msg) >= 6 && msg[:6] == "refuse" {
		fmt.Fprintf(std.Err, "sag: %v\n", err)
		return ExitRefusal
	}
	return fail(std, err)
}

func runSSOLogin(ctx context.Context, profile string, tty *os.File) error {
	return credential.RunSSOLogin(ctx, profile, tty)
}

func makeDaemonStatusFn(r podman.Runner, names instance.Names) func(ctx context.Context) (*credential.DaemonStatusResult, error) {
	return func(ctx context.Context) (*credential.DaemonStatusResult, error) {
		statusCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		out, err := r.Run(statusCtx, nil, "container", "inspect", "--format", "{{.State.Running}}", names.Container())
		if err != nil || strings.TrimSpace(string(out)) != "true" {
			return nil, fmt.Errorf("container %s not running", names.Container())
		}
		out, err = r.Exec(statusCtx, nil, names.Container(), "sag", "dep", "status", "--json")
		if err != nil {
			return nil, fmt.Errorf("dep status: %w", err)
		}
		var result credential.DaemonStatusResult
		if err := json.Unmarshal(bytes.TrimSpace(out), &result); err != nil {
			return nil, fmt.Errorf("parse dep status: %w", err)
		}
		return &result, nil
	}
}

func makeDepReloadFn(r podman.Runner, names instance.Names) func(ctx context.Context, name string, sec []byte) error {
	return func(ctx context.Context, name string, sec []byte) error {
		_, err := r.Exec(ctx, bytes.NewReader(sec), names.Container(), "sag", "dep", "reload", name)
		if err != nil {
			var re *podman.RunError
			if errors.As(err, &re) && (re.ExitCode == 125 || strings.Contains(re.Stderr, "no such container") || strings.Contains(re.Stderr, "container not found")) {
				return nil
			}
			if errors.As(err, &re) && strings.Contains(re.Stderr, "reload failed: "+depstatus.ErrLoginRequired.Error()) {
				return depstatus.ErrLoginRequired
			}
			return err
		}
		return nil
	}
}

func credentialCreateDepFromFlags(fs *flag.FlagSet, name string, std IO) int {
	target := fs.Lookup("target").Value.String()
	region := fs.Lookup("region").Value.String()
	profile := fs.Lookup("profile").Value.String()
	document := fs.Lookup("document").Value.String()
	acceptFailedCheck := fs.Lookup("accept-failed-check").Value.String() == "true"

	if target == "" || region == "" {
		fmt.Fprintln(std.Err, "sag: credential create --kind aws-ssm: --target, --region, and --profile are required")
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
