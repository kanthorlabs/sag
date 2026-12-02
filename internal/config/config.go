package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/postexec"
)

var unknownFieldPattern = regexp.MustCompile(`field (\S+) not found in type`)

const defaultSSMDocument = "AWS-StartPortForwardingSessionToRemoteHost"

const DefaultPath = "/etc/sag/sag.yaml"

type SecretRef string

type Config struct {
	Version      int
	Instance     instance.Names
	Server       Server
	Auth         Auth
	Preflight    Preflight
	Defaults     Defaults
	Storage      Storage
	Dependencies map[string]Dependency
	Resources    map[string]Resource
	Logins       map[string]LoginEntry
}

type LoginEntry struct {
	Command []string
}

type Dependency struct {
	Name     string
	Kind     string
	Target   string
	Region   string
	Profile  string
	Document string
}

type Server struct {
	Listen         string
	TLSCert        SecretRef
	TLSKey         SecretRef
	AllowedOrigins []string
}

type Auth struct {
	Version       int
	TokenLifetime time.Duration
}

type Preflight struct {
	RecheckInterval time.Duration
}

type Defaults struct {
	Limits        Limits
	RedactColumns []string
}

type Limits struct {
	MaxRows                         int
	MaxResultBytes                  int
	MaxCellBytes                    int
	StatementTimeout                time.Duration
	LockTimeout                     time.Duration
	IdleInTransactionSessionTimeout time.Duration
	ConnectTimeout                  time.Duration
	MaxConcurrentPerAgent           int
	PoolSize                        int
}

type Resource struct {
	Name          string
	Kind          string
	Description   string
	Connection    SecretRef
	TLS           core.TLSMode
	TLSCA         SecretRef
	Via           []string
	Agents        []string
	Limits        Limits
	RedactColumns []string
	Grants        []string
}

const (
	schemaVersion          = 1
	defaultListen          = "0.0.0.0:8443"
	defaultAuthVersion     = 1
	defaultTokenLifetime   = 8760 * time.Hour
	minTokenLifetime       = time.Second
	minRecheckInterval     = 10 * time.Second
	maxRecheckInterval     = 10 * time.Minute
	defaultRecheckInterval = maxRecheckInterval
	maxDescriptionRunes    = 500
	secretRefPrefix        = "secret:"
	awsSMRefPrefix         = "aws-sm:"
)

var (
	defaultRedactColumns = []string{"*password*", "*passwd*", "*secret*", "*token*", "*api_key*", "*apikey*", "*private_key*"}
	namePattern          = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	secretNamePattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,252}$`)
	awsNamePattern       = regexp.MustCompile(`^[A-Za-z0-9/_+=.@-]{1,512}$`)
	awsArnPattern        = regexp.MustCompile(`^arn:[a-z][a-z0-9-]*:secretsmanager:[a-z][a-z0-9-]+-[0-9]+:[0-9]{12}:secret:[A-Za-z0-9/_+=.@-]{1,512}$`)
	groupKeyPattern      = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	yamlLinePattern      = regexp.MustCompile(`^(?:yaml: )?line (\d+): `)
	originLabelPattern   = regexp.MustCompile(`^[a-z0-9-]+$`)
	tlsModes             = []core.TLSMode{core.TLSVerifyFull, core.TLSInsecureSkipVerify, core.TLSDisable}
)

type problems []string

func (p *problems) add(path, msg string) {
	*p = append(*p, path+": "+msg)
}

func (p problems) err() error {
	if len(p) == 0 {
		return nil
	}
	return errors.New("config: " + strings.Join(p, "; "))
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

func Parse(data []byte) (*Config, error) {
	raw, err := decode(data)
	if err != nil {
		return nil, err
	}
	var p problems
	cfg := build(raw, &p)
	cfg.Logins = buildLogins(extractLoginsNode(data), &p)
	if err := p.err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func extractLoginsNode(data []byte) *yaml.Node {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "logins" {
			return root.Content[i+1]
		}
	}
	return nil
}

func depUnknownFieldProblems(data []byte) []string {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	var depsNode *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "dependencies" {
			depsNode = root.Content[i+1]
			break
		}
	}
	if depsNode == nil || depsNode.Kind != yaml.MappingNode {
		return nil
	}
	var out []string
	for i := 0; i+1 < len(depsNode.Content); i += 2 {
		depName := depsNode.Content[i].Value
		valNode := depsNode.Content[i+1]
		b, err := yaml.Marshal(valNode)
		if err != nil {
			continue
		}
		var raw rawDependency
		dec := yaml.NewDecoder(bytes.NewReader(b))
		dec.KnownFields(true)
		if decErr := dec.Decode(&raw); decErr != nil {
			var te *yaml.TypeError
			if errors.As(decErr, &te) {
				for _, msg := range te.Errors {
					if m := unknownFieldPattern.FindStringSubmatch(msg); m != nil {
						out = append(out, "dependency "+depName+": unknown field "+m[1])
					}
				}
			}
		}
	}
	return out
}

func decode(data []byte) (rawConfig, error) {
	var raw rawConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return raw, errors.New("config: empty file")
		}
		return raw, buildDecodeError(data, err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return raw, errors.New("config: the file must hold exactly one YAML document")
	}
	return raw, nil
}

func buildDecodeError(data []byte, err error) error {
	var typeErr *yaml.TypeError
	if !errors.As(err, &typeErr) {
		return decodeError(err)
	}
	depProbs := depUnknownFieldProblems(data)
	if len(depProbs) == 0 {
		return decodeError(err)
	}
	var p problems
	for _, msg := range typeErr.Errors {
		if strings.Contains(msg, "not found in type") && strings.Contains(msg, "rawDependency") {
			continue
		}
		p = append(p, yamlProblem(msg, yamlClass(msg)))
	}
	for _, dp := range depProbs {
		p = append(p, dp)
	}
	return p.err()
}

func decodeError(err error) error {
	var typeErr *yaml.TypeError
	if !errors.As(err, &typeErr) {
		return errors.New("config: " + yamlProblem(err.Error(), "invalid YAML syntax"))
	}
	var p problems
	for _, msg := range typeErr.Errors {
		p = append(p, yamlProblem(msg, yamlClass(msg)))
	}
	return p.err()
}

func yamlClass(msg string) string {
	switch {
	case strings.Contains(msg, " not found in type "):
		return "unknown key"
	case strings.Contains(msg, " already defined at line "):
		return "duplicate key"
	case strings.Contains(msg, " cannot unmarshal "):
		return "wrong type"
	default:
		return "invalid value"
	}
}

func yamlProblem(msg, class string) string {
	if m := yamlLinePattern.FindStringSubmatch(msg); m != nil {
		return "line " + m[1] + ": " + class
	}
	return class
}

func buildInstance(raw rawInstance, p *problems) instance.Names {
	n := instance.Default()
	if raw.Name != nil {
		if err := instance.ValidateName(*raw.Name); err != nil {
			p.add("instance.name", `must match ^[a-z][a-z0-9-]{0,30}$`)
		} else {
			n.Name = *raw.Name
		}
	}
	if raw.Port != nil {
		if *raw.Port < 1 || *raw.Port > 65535 {
			p.add("instance.port", "must be from 1 to 65535")
		} else {
			n.Port = *raw.Port
		}
	}
	if raw.Image != nil {
		if *raw.Image == "" {
			p.add("instance.image", "must not be empty")
		} else {
			n.Image = *raw.Image
		}
	}
	return n
}

func build(raw rawConfig, p *problems) *Config {
	cfg := &Config{
		Version:      valueOr(raw.Version, 0),
		Instance:     buildInstance(raw.Instance, p),
		Server:       buildServer(raw.Server, p),
		Auth:         buildAuth(raw.Auth, p),
		Preflight:    buildPreflight(raw.Preflight, p),
		Storage:      buildStorage(raw.Storage, p),
		Dependencies: map[string]Dependency{},
		Resources:    map[string]Resource{},
		Logins:       map[string]LoginEntry{},
	}
	if cfg.Version != schemaVersion {
		p.add("version", "is required and must be 1")
	}

	checkLimits("defaults.limits", raw.Defaults.Limits, false, p)
	checkGlobs(p, "defaults.redact.columns", raw.Defaults.Redact.Columns)
	cfg.Defaults = Defaults{
		Limits:        resolveLimits(raw.Defaults.Limits),
		RedactColumns: defaultRedactColumns,
	}
	if raw.Defaults.Redact.Columns != nil {
		cfg.Defaults.RedactColumns = raw.Defaults.Redact.Columns
	}

	for _, name := range slices.Sorted(maps.Keys(raw.Dependencies)) {
		cfg.Dependencies[name] = buildDependency(name, raw.Dependencies[name], p)
	}

	for _, name := range slices.Sorted(maps.Keys(raw.Resources)) {
		cfg.Resources[name] = buildResource(name, raw.Resources[name], raw.Defaults.Limits, cfg.Defaults.RedactColumns, cfg.Dependencies, p)
	}

	if cfg.Storage.AWS.Region != "" || cfg.Storage.AWS.Credentials != "" || cfg.Storage.AWS.Profile != "" {
		for resName, r := range cfg.Resources {
			if hasAWSSMRef(r.Connection) || hasAWSSMRef(r.TLSCA) {
				if cfg.Storage.AWS.Region == "" {
					p.add("storage.aws.region", "is required when an aws-sm: reference is present (resource "+resName+")")
				}
				if cfg.Storage.AWS.Credentials == "" && cfg.Storage.AWS.Profile == "" {
					p.add("storage.aws", "credentials or profile is required when an aws-sm: reference is present (resource "+resName+")")
				}
				break
			}
		}
	} else {
		for resName, r := range cfg.Resources {
			if hasAWSSMRef(r.Connection) && !isGroupedRef(r.Connection) {
				p.add("storage.aws", "region and credentials or profile are required when an aws-sm: reference is present (resource "+resName+")")
				break
			}
			if hasAWSSMRef(r.TLSCA) && !isGroupedRef(r.TLSCA) {
				p.add("storage.aws", "region and credentials or profile are required when an aws-sm: reference is present (resource "+resName+")")
				break
			}
		}
	}

	checkGroupedRefs(cfg, p)

	return cfg
}

func buildLogins(node *yaml.Node, p *problems) map[string]LoginEntry {
	result := map[string]LoginEntry{}
	if node == nil {
		return result
	}
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		p.add("logins", "must be a map")
		return result
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i].Value
		valNode := node.Content[i+1]
		entry, ok := buildLoginEntry(key, valNode, p)
		if ok {
			result[key] = entry
		}
	}
	return result
}

func buildLoginEntry(key string, node *yaml.Node, p *problems) (LoginEntry, bool) {
	slash := strings.Index(key, "/")
	if slash < 0 {
		p.add("login "+key, "key must be <provider>/<profile>")
		return LoginEntry{}, false
	}
	provider := key[:slash]
	if provider != "aws" {
		p.add("login "+key, "unknown provider "+provider)
		return LoginEntry{}, false
	}
	if node.Kind != yaml.MappingNode {
		p.add("login "+key, "must be a mapping")
		return LoginEntry{}, false
	}
	var command []string
	hasCommand := false
	ok := true
	for j := 0; j+1 < len(node.Content); j += 2 {
		field := node.Content[j].Value
		valNode := node.Content[j+1]
		switch field {
		case "command":
			hasCommand = true
			if valNode.Kind != yaml.SequenceNode {
				p.add("login "+key, "command must be a list")
				ok = false
			} else {
				for _, item := range valNode.Content {
					command = append(command, item.Value)
				}
			}
		default:
			p.add("login "+key, "unknown field "+field)
			ok = false
		}
	}
	if !ok {
		return LoginEntry{}, false
	}
	if !hasCommand || len(command) == 0 {
		p.add("login "+key, "command is required")
		return LoginEntry{}, false
	}
	if command[0] == "" {
		p.add("login "+key, "command[0] must not be empty")
		return LoginEntry{}, false
	}
	return LoginEntry{Command: command}, true
}

func buildStorage(raw rawStorage, p *problems) Storage {
	s := Storage{
		Groups: map[string]Group{},
	}
	if raw.AWS.Profile != "" && raw.AWS.Credentials != "" {
		p.add("storage.aws.profile", "cannot be set together with storage.aws.credentials")
	}
	if raw.AWS.Region != "" || raw.AWS.Credentials != "" || raw.AWS.Profile != "" {
		s.AWS.Region = raw.AWS.Region
		if raw.AWS.Profile != "" {
			s.AWS.Profile = raw.AWS.Profile
		} else {
			s.AWS.Credentials = secretRef(p, "storage.aws.credentials", raw.AWS.Credentials, false)
		}
	}

	type itemKey struct {
		backend string
		item    string
	}
	seen := map[itemKey]string{}
	for _, gname := range slices.Sorted(maps.Keys(raw.Groups)) {
		g := raw.Groups[gname]
		gpath := "storage.groups." + gname
		if !namePattern.MatchString(gname) {
			p.add(gpath, "group name must match "+namePattern.String())
		}
		if g.Backend == "" {
			p.add(gpath+".backend", "is required")
		} else if g.Backend != "podman" && g.Backend != "aws-sm" {
			p.add(gpath+".backend", "must be podman or aws-sm")
		}
		if g.Item == "" {
			p.add(gpath+".item", "is required")
		} else {
			itemValid := false
			if g.Backend == "aws-sm" {
				isARN := awsArnPattern.MatchString(g.Item)
				isName := awsNamePattern.MatchString(g.Item)
				if !isARN && !isName {
					p.add(gpath+".item", "must match "+awsNamePattern.String()+" or be a Secrets Manager ARN")
				} else {
					itemValid = true
					if isARN {
						writable := true
						if g.Writable != nil {
							writable = *g.Writable
						}
						if writable {
							p.add(gpath+".item", "an ARN item requires writable: false")
						}
						if s.AWS.Region != "" {
							if r := arnRegion(g.Item); r != s.AWS.Region {
								p.add(gpath+".item", "ARN region "+r+" differs from storage.aws.region")
							}
						}
					}
				}
			} else {
				if !secretNamePattern.MatchString(g.Item) {
					p.add(gpath+".item", "must match "+secretNamePattern.String())
				} else {
					itemValid = true
				}
			}
			if itemValid {
				ik := itemKey{backend: g.Backend, item: g.Item}
				if prev, ok := seen[ik]; ok {
					names := []string{gname, prev}
					slices.Sort(names)
					p.add("storage.groups."+names[1]+".item", "duplicates the item of group "+names[0])
				} else {
					seen[ik] = gname
				}
			}
		}
		if g.Backend == "aws-sm" && s.AWS.Region == "" && s.AWS.Credentials == "" && s.AWS.Profile == "" {
			p.add("storage.aws", "region and credentials or profile are required when an aws-sm group is declared (group "+gname+")")
		}
		writable := true
		if g.Writable != nil {
			writable = *g.Writable
		}
		s.Groups[gname] = Group{Backend: g.Backend, Item: g.Item, Writable: writable}
	}

	if raw.DefaultGroup != "" {
		if _, ok := s.Groups[raw.DefaultGroup]; !ok {
			p.add("storage.default_group", "names no group in storage.groups")
		}
		s.DefaultGroup = raw.DefaultGroup
	}

	return s
}

func hasAWSSMRef(ref SecretRef) bool {
	return strings.HasPrefix(string(ref), awsSMRefPrefix)
}

func buildServer(raw rawServer, p *problems) Server {
	s := Server{
		Listen:         valueOr(raw.Listen, defaultListen),
		TLSCert:        secretRef(p, "server.tls_cert", raw.TLSCert, true),
		TLSKey:         secretRef(p, "server.tls_key", raw.TLSKey, true),
		AllowedOrigins: raw.AllowedOrigins,
	}
	if !validListen(s.Listen) {
		p.add("server.listen", "must be <host>:<port>")
	}
	for i, origin := range s.AllowedOrigins {
		if !validOrigin(origin) {
			p.add(fmt.Sprintf("server.allowed_origins[%d]", i), "must be a serialized origin <scheme>://<host>[:<port>] with scheme http or https, a lowercase host, no default port, and no path")
		}
	}
	return s
}

func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return false
	}
	if u.Scheme+"://"+u.Host != origin || strings.HasSuffix(u.Host, ":") || !validOriginHost(u) {
		return false
	}
	port := u.Port()
	if port == "" {
		return true
	}
	n, err := strconv.Atoi(port)
	defaultPort := u.Scheme == "http" && n == 80 || u.Scheme == "https" && n == 443
	return err == nil && strconv.Itoa(n) == port && n >= 1 && n <= 65535 && !defaultPort
}

func validOriginHost(u *url.URL) bool {
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is6() && addr.Zone() == "" && addr.String() == host
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Is4() && addr.String() == host
	}
	labels := strings.Split(host, ".")
	last := labels[len(labels)-1]
	if strings.Trim(last, "0123456789") == "" || strings.HasPrefix(last, "0x") {
		return false
	}
	for _, label := range labels {
		if !originLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func validListen(addr string) bool {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func buildAuth(raw rawAuth, p *problems) Auth {
	a := Auth{
		Version:       valueOr(raw.Version, defaultAuthVersion),
		TokenLifetime: valueOr(raw.TokenLifetime, defaultTokenLifetime),
	}
	if a.Version < 1 {
		p.add("auth.version", "must be a positive integer")
	}
	if a.TokenLifetime < minTokenLifetime {
		p.add("auth.token_lifetime", "must be at least "+minTokenLifetime.String())
	}
	return a
}

func buildPreflight(raw rawPreflight, p *problems) Preflight {
	interval := valueOr(raw.RecheckInterval, defaultRecheckInterval)
	if interval < minRecheckInterval || interval > maxRecheckInterval {
		p.add("preflight.recheck_interval", fmt.Sprintf("must be from %s to %s", minRecheckInterval, maxRecheckInterval))
	}
	return Preflight{RecheckInterval: interval}
}

func buildDependency(name string, raw rawDependency, p *problems) Dependency {
	path := "dependency " + name
	if !namePattern.MatchString(name) {
		p.add(path, "name must match "+namePattern.String())
	}
	if raw.Via != "" {
		p.add(path, "via on a dependency is not supported in this version")
	}
	if raw.Kind == "" {
		p.add(path, "kind is required")
	} else if _, ok := core.LookupDep(raw.Kind); !ok {
		p.add(path, "unknown kind "+raw.Kind)
	}
	if raw.Target == "" {
		p.add(path, "target is required")
	}
	if raw.Region == "" {
		p.add(path, "region is required")
	}
	if raw.Profile == "" {
		p.add(path, "profile is required")
	}
	doc := raw.Document
	if doc == "" {
		doc = defaultSSMDocument
	}
	return Dependency{
		Name:     name,
		Kind:     raw.Kind,
		Target:   raw.Target,
		Region:   raw.Region,
		Profile:  raw.Profile,
		Document: doc,
	}
}

func buildResource(name string, raw rawResource, defaults rawLimits, redact []string, deps map[string]Dependency, p *problems) Resource {
	path := "resources." + name
	if !namePattern.MatchString(name) {
		path = "resources.<invalid name>"
		p.add(path, "name must match "+namePattern.String())
	}
	connRef := parseSecretRef(p, path+".connection", raw.Connection, true)
	tlscaRef := parseSecretRef(p, path+".tls_ca", raw.TLSCA, false)
	if isGroupedRef(tlscaRef) {
		p.add(path+".tls_ca", "a group reference is allowed only in connection")
		tlscaRef = ""
	}
	r := Resource{
		Name:          name,
		Kind:          raw.Kind,
		Description:   raw.Description,
		Connection:    connRef,
		TLS:           core.TLSMode(raw.TLS),
		TLSCA:         tlscaRef,
		Via:           raw.Via,
		Agents:        raw.Agents,
		Limits:        resolveLimits(mergeLimits(defaults, raw.Limits)),
		RedactColumns: slices.Concat(redact, raw.Redact.Columns),
	}
	if len(raw.Via) > 1 {
		p.add(path, "via accepts at most one dependency in this version")
	}
	for _, depName := range raw.Via {
		if _, ok := deps[depName]; !ok {
			p.add(path, "via references unknown dependency "+depName)
		}
	}
	if r.Kind == "" {
		p.add(path+".kind", "is required")
	} else if !namePattern.MatchString(r.Kind) {
		p.add(path+".kind", "must match "+namePattern.String())
	}
	if utf8.RuneCountInString(r.Description) > maxDescriptionRunes {
		p.add(path+".description", fmt.Sprintf("must be at most %d characters", maxDescriptionRunes))
	}
	if r.TLS == "" {
		r.TLS = core.TLSVerifyFull
	}
	if !slices.Contains(tlsModes, r.TLS) {
		p.add(path+".tls", "must be verify-full, insecure-skip-verify, or disable")
	}
	if r.Agents == nil {
		p.add(path+".agents", "is required")
	}
	for i, sub := range r.Agents {
		if !namePattern.MatchString(sub) {
			p.add(fmt.Sprintf("%s.agents[%d]", path, i), "must match "+namePattern.String())
		}
	}
	checkLimits(path+".limits", raw.Limits, true, p)
	checkGlobs(p, path+".redact.columns", raw.Redact.Columns)
	r.Grants = []string{}
	seen := map[string]int{}
	for i, name := range raw.Grants {
		grantPath := fmt.Sprintf("%s.grants[%d]", path, i)
		g, ok := core.LookupGrant(name)
		if !ok {
			p.add(grantPath, "unknown grant "+name)
			continue
		}
		if r.Kind != "" && !slices.Contains(g.Kinds, r.Kind) {
			p.add(grantPath, fmt.Sprintf("grant %s does not apply to kind %s", name, r.Kind))
			continue
		}
		if prev, dup := seen[name]; dup {
			p.add(grantPath, fmt.Sprintf("duplicates grants[%d]", prev))
			continue
		}
		seen[name] = i
		r.Grants = append(r.Grants, name)
	}
	return r
}

func secretRef(p *problems, path, value string, required bool) SecretRef {
	if value == "" {
		if required {
			p.add(path, "is required")
		}
		return ""
	}
	name, ok := strings.CutPrefix(value, secretRefPrefix)
	if !ok || !secretNamePattern.MatchString(name) {
		p.add(path, "must be a secret reference secret:<name>; inline values are rejected")
		return ""
	}
	return SecretRef(name)
}

func parseSecretRef(p *problems, path, value string, required bool) SecretRef {
	if value == "" {
		if required {
			p.add(path, "is required")
		}
		return ""
	}
	if name, ok := strings.CutPrefix(value, secretRefPrefix); ok {
		if item, key, isGrouped := strings.Cut(name, "#"); isGrouped {
			if !secretNamePattern.MatchString(item) {
				p.add(path, "must be a secret reference secret:<name>; inline values are rejected")
				return ""
			}
			if !groupKeyPattern.MatchString(key) {
				p.add(path, "group key must match "+groupKeyPattern.String())
				return ""
			}
			return SecretRef(item + "#" + key)
		}
		if !secretNamePattern.MatchString(name) {
			p.add(path, "must be a secret reference secret:<name>; inline values are rejected")
			return ""
		}
		return SecretRef(name)
	}
	if name, ok := strings.CutPrefix(value, awsSMRefPrefix); ok {
		if item, key, isGrouped := strings.Cut(name, "#"); isGrouped {
			if !awsNamePattern.MatchString(item) && !awsArnPattern.MatchString(item) {
				p.add(path, "must be a valid aws-sm reference aws-sm:<name> matching "+awsNamePattern.String())
				return ""
			}
			if !groupKeyPattern.MatchString(key) {
				p.add(path, "group key must match "+groupKeyPattern.String())
				return ""
			}
			return SecretRef(awsSMRefPrefix + item + "#" + key)
		}
		if !awsNamePattern.MatchString(name) {
			p.add(path, "must be a valid aws-sm reference aws-sm:<name> matching "+awsNamePattern.String())
			return ""
		}
		return SecretRef(awsSMRefPrefix + name)
	}
	p.add(path, "must be a secret reference secret:<name> or aws-sm:<name>; inline values are rejected")
	return ""
}

func isGroupedRef(ref SecretRef) bool {
	s := string(ref)
	if strings.HasPrefix(s, awsSMRefPrefix) {
		s = strings.TrimPrefix(s, awsSMRefPrefix)
	}
	return strings.Contains(s, "#")
}

func groupItemFromRef(ref SecretRef) string {
	s := string(ref)
	if strings.HasPrefix(s, awsSMRefPrefix) {
		s = strings.TrimPrefix(s, awsSMRefPrefix)
	}
	item, _, _ := strings.Cut(s, "#")
	return item
}

func arnRegion(arn string) string {
	parts := strings.SplitN(arn, ":", 7)
	if len(parts) >= 4 {
		return parts[3]
	}
	return ""
}

func checkGlobs(p *problems, key string, patterns []string) {
	for i, pattern := range patterns {
		if _, err := postexec.CompileGlob(pattern); err != nil {
			p.add(fmt.Sprintf("%s[%d]", key, i), "is not a valid glob")
		}
	}
}

func checkGroupedRefs(cfg *Config, p *problems) {
	for resName, r := range cfg.Resources {
		if !isGroupedRef(r.Connection) {
			continue
		}
		path := "resources." + resName + ".connection"
		item := groupItemFromRef(r.Connection)
		backend := "podman"
		if hasAWSSMRef(r.Connection) {
			backend = "aws-sm"
		}
		_, _, key, _ := splitGroupedRef(r.Connection)
		var matchedGroup string
		for gname, g := range cfg.Storage.Groups {
			if g.Item == item && g.Backend == backend {
				matchedGroup = gname
				break
			}
		}
		if matchedGroup == "" {
			p.add(path, "item "+item+" is not the item of a declared "+backend+" group")
			continue
		}
		g := cfg.Storage.Groups[matchedGroup]
		if g.Writable && key != resName+".conn" {
			p.add(path, "key must be "+resName+".conn in writable group "+matchedGroup)
		}
	}
}

func splitGroupedRef(ref SecretRef) (backend, item, key string, ok bool) {
	s := string(ref)
	if strings.HasPrefix(s, awsSMRefPrefix) {
		s = strings.TrimPrefix(s, awsSMRefPrefix)
		backend = "aws-sm"
	} else {
		backend = "podman"
	}
	item, key, ok = strings.Cut(s, "#")
	return
}

func (c *Config) SecretNames() []string {
	var names []string
	for _, ref := range []SecretRef{c.Server.TLSCert, c.Server.TLSKey} {
		if ref != "" && !hasAWSSMRef(ref) {
			names = append(names, string(ref))
		}
	}
	if c.Storage.AWS.Credentials != "" && !hasAWSSMRef(c.Storage.AWS.Credentials) {
		names = append(names, string(c.Storage.AWS.Credentials))
	}
	for _, r := range c.Resources {
		if r.Connection != "" && !hasAWSSMRef(r.Connection) {
			if isGroupedRef(r.Connection) {
				names = append(names, groupItemFromRef(r.Connection))
			} else {
				names = append(names, string(r.Connection))
			}
		}
		if r.TLSCA != "" && !hasAWSSMRef(r.TLSCA) {
			names = append(names, string(r.TLSCA))
		}
	}
	for depName, d := range c.Dependencies {
		if d.Kind == "aws-ssm" {
			names = append(names, c.Instance.DepSecret(depName))
		}
	}
	if c.Storage.AWS.Profile != "" {
		names = append(names, c.Instance.StorageSSOSecret())
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (c *Config) HasAgent(sub string) bool {
	for _, r := range c.Resources {
		if slices.Contains(r.Agents, sub) {
			return true
		}
	}
	return false
}
