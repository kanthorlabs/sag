package credential

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/stepline"
)

var ErrResourceNotFound = errors.New("resource not found")

const (
	backendPodman      = "podman"
	roleConn           = "connection"
	roleTLSCA          = "tls_ca"
	renewThresholdDays = 30 * 24 * time.Hour
)

type SecretEntry struct {
	Name      string     `json:"name"`
	Backend   string     `json:"backend"`
	Role      string     `json:"role"`
	Exists    *bool      `json:"exists"`
	Owned     bool       `json:"owned"`
	CreatedAt *time.Time `json:"created_at"`
	Mounted   *bool      `json:"mounted,omitempty"`
}

type Entry struct {
	Name             string        `json:"name"`
	Kind             string        `json:"kind"`
	Description      string        `json:"description"`
	TLS              string        `json:"tls"`
	Agents           []string      `json:"agents"`
	Secrets          []SecretEntry `json:"secrets"`
	ContainerRunning *bool         `json:"container_running,omitempty"`
}

type DepSecretEntry struct {
	Name      string     `json:"name"`
	Backend   string     `json:"backend"`
	Exists    *bool      `json:"exists"`
	CreatedAt *time.Time `json:"created_at"`
}

type DepEntry struct {
	Name    string         `json:"name"`
	Kind    string         `json:"kind"`
	Region  string         `json:"region"`
	Profile string         `json:"profile"`
	State   string         `json:"state"`
	UsedBy  []string       `json:"used_by"`
	Secret  DepSecretEntry `json:"secret"`
}

type ListDepsOptions struct {
	SAGYaml  string
	Backend  secret.SecureStorage
	Instance instance.Names
}

func DepSecretName(name string) string {
	return instance.Default().DepSecret(name)
}

func resolveListDepsInstance(opts ListDepsOptions) instance.Names {
	if opts.Instance.Name == "" {
		return instance.Default()
	}
	return opts.Instance
}

func ListDeps(ctx context.Context, opts ListDepsOptions) ([]DepEntry, error) {
	cfg, err := loadConfig(opts.SAGYaml)
	if err != nil {
		return nil, err
	}

	inst := resolveListDepsInstance(opts)
	usedBy := map[string][]string{}
	for rname, r := range cfg.Resources {
		for _, via := range r.Via {
			usedBy[via] = append(usedBy[via], rname)
		}
	}
	for k := range usedBy {
		slices.Sort(usedBy[k])
	}

	names := slices.Sorted(maps.Keys(cfg.Dependencies))
	entries := make([]DepEntry, 0, len(names))
	for _, name := range names {
		d := cfg.Dependencies[name]
		secName := inst.DepSecret(name)
		sec := DepSecretEntry{
			Name:    secName,
			Backend: backendPodman,
		}
		if opts.Backend != nil {
			meta, merr := opts.Backend.Metadata(ctx, secName)
			if merr == nil {
				exists := true
				sec.Exists = &exists
				sec.CreatedAt = &meta.CreatedAt
			} else if errors.Is(merr, secret.ErrNotFound) {
				exists := false
				sec.Exists = &exists
			}
		}
		ub := usedBy[name]
		if ub == nil {
			ub = []string{}
		}
		entries = append(entries, DepEntry{
			Name:    name,
			Kind:    d.Kind,
			Region:  d.Region,
			Profile: d.Profile,
			State:   "unknown",
			UsedBy:  ub,
			Secret:  sec,
		})
	}
	return entries, nil
}

type podmanInspector interface {
	ContainerInspect(ctx context.Context, name string) (podman.Container, error)
	Run(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error)
}

type ListOptions struct {
	SAGYaml    string
	CAPem      string
	Backend    secret.SecureStorage
	AWSBackend secret.SecureStorage
	Podman     podmanInspector
	Stderr     io.Writer
	Instance   instance.Names
}

type InspectOptions struct {
	SAGYaml    string
	CAPem      string
	Backend    secret.SecureStorage
	AWSBackend secret.SecureStorage
	Podman     podmanInspector
	Stderr     io.Writer
	Instance   instance.Names
}

func resolveListInstance(opts ListOptions) instance.Names {
	if opts.Instance.Name == "" {
		return instance.Default()
	}
	return opts.Instance
}

func resolveInspectInstance(opts InspectOptions) instance.Names {
	if opts.Instance.Name == "" {
		return instance.Default()
	}
	return opts.Instance
}

func List(ctx context.Context, opts ListOptions) ([]Entry, error) {
	cfg, err := loadConfig(opts.SAGYaml)
	if err != nil {
		return nil, err
	}

	warnExpiry(opts.CAPem, opts.Stderr, time.Now())

	inst := resolveListInstance(opts)
	mountedSecrets, _ := getMountedSecrets(ctx, opts.Podman, inst)

	names := slices.Sorted(maps.Keys(cfg.Resources))
	entries := make([]Entry, 0, len(names))
	for _, name := range names {
		r := cfg.Resources[name]
		e, err := buildEntry(ctx, name, r, cfg.Storage.Groups, opts.Backend, opts.AWSBackend, mountedSecrets, opts.Stderr, inst)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func Inspect(ctx context.Context, name string, opts InspectOptions) (Entry, error) {
	cfg, err := loadConfig(opts.SAGYaml)
	if err != nil {
		return Entry{}, err
	}

	r, ok := cfg.Resources[name]
	if !ok {
		return Entry{}, fmt.Errorf("resource %s not found: %w", name, ErrResourceNotFound)
	}

	warnExpiry(opts.CAPem, opts.Stderr, time.Now())

	inst := resolveInspectInstance(opts)
	mountedSecrets, _ := getMountedSecrets(ctx, opts.Podman, inst)

	e, err := buildEntry(ctx, name, r, cfg.Storage.Groups, opts.Backend, opts.AWSBackend, mountedSecrets, opts.Stderr, inst)
	if err != nil {
		return Entry{}, err
	}
	e.Secrets = append(e.Secrets, labeledSecretEntries(ctx, name, opts.Backend, e.Secrets, mountedSecrets, inst)...)

	running := containerRunning(ctx, opts.Podman, inst)
	e.ContainerRunning = &running
	return e, nil
}

func loadConfig(path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &config.Config{}, nil
		}
		return nil, err
	}
	return cfg, nil
}

func warnExpiry(caPEM string, w io.Writer, now time.Time) {
	if w == nil || caPEM == "" {
		return
	}
	data, err := os.ReadFile(caPEM)
	if err != nil {
		return
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return
	}
	if cert.NotAfter.Sub(now) < renewThresholdDays {
		date := cert.NotAfter.UTC().Format("2006-01-02")
		sw := stepline.New(w)
		sw.Line(stepline.StatusWarn, "endpoint", "certificate expires "+date+"; run sag bootstrap")
	}
}

func getMountedSecrets(ctx context.Context, pm podmanInspector, names instance.Names) (map[string]bool, error) {
	if pm == nil {
		return nil, nil
	}
	info, err := pm.ContainerInspect(ctx, names.Container())
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool, len(info.Secrets))
	for _, s := range info.Secrets {
		m[s.Name] = true
	}
	return m, nil
}

func containerRunning(ctx context.Context, pm podmanInspector, names instance.Names) bool {
	if pm == nil {
		return false
	}
	out, err := pm.Run(ctx, nil, "container", "inspect", names.Container(), "--format", "{{.State.Running}}")
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}

func buildEntry(
	ctx context.Context,
	name string,
	r config.Resource,
	groups map[string]config.Group,
	backend secret.SecureStorage,
	awsBackend secret.SecureStorage,
	mountedSecrets map[string]bool,
	stderr io.Writer,
	inst instance.Names,
) (Entry, error) {
	agents := r.Agents
	if agents == nil {
		agents = []string{}
	}

	e := Entry{
		Name:        name,
		Kind:        r.Kind,
		Description: r.Description,
		TLS:         string(r.TLS),
		Agents:      agents,
		Secrets:     []SecretEntry{},
	}

	type secretSpec struct {
		name string
		role string
	}
	specs := []secretSpec{{name: string(r.Connection), role: roleConn}}
	if r.TLSCA != "" {
		specs = append(specs, secretSpec{name: string(r.TLSCA), role: roleTLSCA})
	}

	unreachableWarned := false
	for _, sp := range specs {
		se, warnedBackend, err := buildSecretEntry(ctx, sp.name, sp.role, name, groups, backend, awsBackend, mountedSecrets, inst)
		if err != nil {
			return Entry{}, err
		}
		if warnedBackend != "" && !unreachableWarned {
			unreachableWarned = true
			if stderr != nil {
				sw := stepline.New(stderr)
				sw.Line(stepline.StatusWarn, "backend", warnedBackend+" unreachable; secret metadata unavailable")
			}
		}
		e.Secrets = append(e.Secrets, se)
	}
	return e, nil
}

func buildSecretEntry(
	ctx context.Context,
	ref, role, resourceName string,
	groups map[string]config.Group,
	backend secret.SecureStorage,
	awsBackend secret.SecureStorage,
	mountedSecrets map[string]bool,
	inst instance.Names,
) (SecretEntry, string, error) {
	var secretName, b, metaName string
	var chosenBackend secret.SecureStorage
	isPodman := true
	isGrouped := false
	groupOwned := false

	if strings.HasPrefix(ref, secret.BackendAWSSM+":") {
		inner := strings.TrimPrefix(ref, secret.BackendAWSSM+":")
		if item, _, ok := strings.Cut(inner, "#"); ok {
			isGrouped = true
			metaName = item
			secretName = inner
			groupOwned = groupIsWritable(groups, item, "aws-sm")
		} else {
			metaName = inner
			secretName = inner
		}
		b = secret.BackendAWSSM
		chosenBackend = awsBackend
		isPodman = false
	} else {
		if item, _, ok := strings.Cut(ref, "#"); ok {
			isGrouped = true
			metaName = item
			secretName = ref
			groupOwned = groupIsWritable(groups, item, "podman")
		} else {
			metaName = ref
			secretName = ref
		}
		b = backendPodman
		chosenBackend = backend
	}

	se := SecretEntry{
		Name:    secretName,
		Backend: b,
		Role:    role,
		Owned:   groupOwned,
	}

	warnedBackend := ""
	if chosenBackend != nil {
		meta, err := chosenBackend.Metadata(ctx, metaName)
		if err != nil {
			if errors.Is(err, secret.ErrNotFound) {
				exists := false
				se.Exists = &exists
			} else if errors.Is(err, secret.ErrUnavailable) {
				warnedBackend = b
			} else {
				return SecretEntry{}, "", err
			}
		} else {
			exists := true
			se.Exists = &exists
			se.CreatedAt = &meta.CreatedAt
			if !isGrouped {
				se.Owned = meta.Labels["sag.resource"] == resourceName && ownsSecret(meta.Labels, inst)
			}
		}
	}

	if isPodman {
		mounted := mountedSecrets[metaName]
		se.Mounted = &mounted
	}

	return se, warnedBackend, nil
}

func groupIsWritable(groups map[string]config.Group, item, backend string) bool {
	for _, g := range groups {
		if g.Item == item && g.Backend == backend {
			return g.Writable
		}
	}
	return false
}

func labeledSecretEntries(ctx context.Context, resource string, backend secret.SecureStorage, listed []SecretEntry, mountedSecrets map[string]bool, inst instance.Names) []SecretEntry {
	if backend == nil {
		return nil
	}
	metas, err := backend.List(ctx, map[string]string{"sag.resource": resource})
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, se := range listed {
		seen[se.Name] = true
	}
	var entries []SecretEntry
	for _, m := range metas {
		if seen[m.Name] || !ownsSecret(m.Labels, inst) {
			continue
		}
		exists := true
		mounted := mountedSecrets[m.Name]
		created := m.CreatedAt
		entries = append(entries, SecretEntry{
			Name:      m.Name,
			Backend:   secret.BackendPodman,
			Role:      m.Labels["sag.role"],
			Exists:    &exists,
			Owned:     true,
			CreatedAt: &created,
			Mounted:   &mounted,
		})
	}
	slices.SortFunc(entries, func(a, b SecretEntry) int { return strings.Compare(a.Name, b.Name) })
	return entries
}
