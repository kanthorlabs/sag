package credential

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/deploy"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/testhook"
)

type UpdateOptions struct {
	Name        string
	Via         string
	NoVia       bool
	Agents      []string
	HasAgents   bool
	Description string
	HasDesc     bool
	Rename      string

	CfgDir       string
	Backend      secret.SecureStorage
	AWSBackend   secret.SecureStorage
	GroupStorage func(group string) secret.GroupStorage
	ServiceStart func(ctx context.Context, out io.Writer) error
	PodmanExec   func(ctx context.Context, args ...string) error
	PipeCopy     func(ctx context.Context, catArgs []string, createArgs []string) error
	OpenTTY      func() (*os.File, error)
	Image        string
	Instance     instance.Names
	Out          io.Writer
	Err          io.Writer

	configCheckFn func(data []byte) error
}

func Update(ctx context.Context, opts UpdateOptions) error {
	if opts.Instance.Name == "" {
		opts.Instance = instance.Default()
	}
	if opts.configCheckFn == nil {
		opts.configCheckFn = func(data []byte) error {
			_, err := config.Parse(data)
			return err
		}
	}
	if opts.HasAgents {
		if err := ValidateAgents(opts.Agents); err != nil {
			return err
		}
	}
	if opts.Rename != "" {
		return updateRename(ctx, opts)
	}
	return updateNonRename(ctx, opts)
}

func updateNonRename(ctx context.Context, opts UpdateOptions) error {
	sagYaml := filepath.Join(opts.CfgDir, "sag.yaml")

	snapshot, err := snapshotYAML(opts.CfgDir)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(sagYaml)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("resource %s not found", opts.Name)
		}
		return err
	}

	cfg, err := config.Parse(data)
	if err != nil {
		return err
	}

	if _, ok := cfg.Resources[opts.Name]; !ok {
		return fmt.Errorf("resource %s not found", opts.Name)
	}

	if opts.Via != "" {
		if _, ok := cfg.Dependencies[opts.Via]; !ok {
			return fmt.Errorf("dependency %s not found", opts.Via)
		}
	}

	newData, err := applyNonRenameChanges(data, opts.Name, opts)
	if err != nil {
		return err
	}

	if err := opts.configCheckFn(newData); err != nil {
		return err
	}
	testhook.RecordCredUpdateConfigCheck()

	if err := writeYAMLAtomic(sagYaml, newData); err != nil {
		return err
	}
	fmt.Fprintln(opts.Out, "ok sag.yaml")

	if err := opts.ServiceStart(ctx, opts.Out); err != nil {
		if rbErr := nonRenameRollback(ctx, opts, snapshot); rbErr != nil {
			return rbErr
		}
		return err
	}
	fmt.Fprintln(opts.Out, "ok sag restarted")

	if testhook.FailCredUpdateResourceTest() {
		if rbErr := nonRenameRollback(ctx, opts, snapshot); rbErr != nil {
			return rbErr
		}
		return errors.New("test hook: fail at step 7")
	}

	if err := opts.PodmanExec(ctx, "exec", opts.Instance.Container(), "sag", "resource", "test", opts.Name); err != nil {
		if rbErr := nonRenameRollback(ctx, opts, snapshot); rbErr != nil {
			return rbErr
		}
		return err
	}
	fmt.Fprintf(opts.Out, "ok %s; SAG restarted\n", opts.Name)
	return nil
}

func nonRenameRollback(ctx context.Context, opts UpdateOptions, snapshot []byte) error {
	if err := restoreYAML(opts.CfgDir, snapshot); err != nil {
		fmt.Fprintf(opts.Err, "fail rollback restore sag.yaml: %v\n", err)
		return err
	}
	if err := opts.ServiceStart(ctx, opts.Out); err != nil {
		fmt.Fprintln(opts.Out, "fail sag restart failed; run sag service start")
		return err
	}
	return nil
}

func updateRename(ctx context.Context, opts UpdateOptions) error {
	sagYaml := filepath.Join(opts.CfgDir, "sag.yaml")

	snapshot, err := snapshotYAML(opts.CfgDir)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(sagYaml)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("resource %s not found", opts.Name)
		}
		return err
	}

	cfg, err := config.Parse(data)
	if err != nil {
		return err
	}

	if _, ok := cfg.Resources[opts.Name]; !ok {
		return fmt.Errorf("resource %s not found", opts.Name)
	}
	if _, ok := cfg.Resources[opts.Rename]; ok {
		return fmt.Errorf("resource %s exists; run sag credential delete %s first", opts.Rename, opts.Rename)
	}

	if opts.Via != "" {
		if _, ok := cfg.Dependencies[opts.Via]; !ok {
			return fmt.Errorf("dependency %s not found", opts.Via)
		}
	}

	newData, err := applyRenameChanges(data, opts.Name, opts.Rename, opts)
	if err != nil {
		return err
	}

	if err := opts.configCheckFn(newData); err != nil {
		return err
	}
	testhook.RecordCredUpdateConfigCheck()

	res := cfg.Resources[opts.Name]
	kind := res.Kind

	if readOnlyGroup := resolveReadOnlyGroup(res, cfg); readOnlyGroup != "" {
		return fmt.Errorf("group %s is read-only; cannot rename in a read-only group", readOnlyGroup)
	}

	owned, unowned, err := collectDedicatedSecrets(ctx, opts.Name, cfg, opts)
	if err != nil {
		return err
	}

	for _, s := range append(owned, unowned...) {
		if err := checkNewDedicatedSecretAbsent(ctx, s, opts.Name, opts.Rename, opts); err != nil {
			return err
		}
	}

	tty, err := opts.OpenTTY()
	if err != nil {
		return fmt.Errorf("open /dev/tty: %w", prompt.ErrNoTerminal)
	}
	defer tty.Close()

	printRenameConfirmInfo(tty, opts.Name, res, owned, unowned)
	fmt.Fprintf(tty, "type the new name to confirm: ")
	typed, readErr := readConfirmLine(tty)
	if readErr != nil {
		return fmt.Errorf("read confirmation: %w", readErr)
	}
	if typed != opts.Rename {
		return ErrDeleteWrongName
	}

	var createdPodman []string
	var createdAWS []string
	var addedGroupKeys []groupKeyRef

	podmanOwned, podmanUnowned, awsOwned, awsUnowned := splitByBackend(owned, unowned)

	for _, s := range append(podmanOwned, podmanUnowned...) {
		newSName := renameSecretName(s.Name, opts.Name, opts.Rename, secret.BackendPodman, opts.Instance)
		labels := map[string]string{
			"sag.resource": opts.Rename,
			"sag.kind":     kind,
			"sag.role":     s.Role,
			"sag.instance": opts.Instance.Name,
		}
		var catArgs []string
		if s.Adopted && opts.Image != "" {
			catArgs = []string{"run", "--rm", "--network=none", "--read-only", "--secret", deploy.DefaultFlags.Product.Secret(s.Name, s.Name, ""), opts.Image, "secret", "cat", s.Name}
		} else {
			catArgs = []string{"exec", opts.Instance.Container(), "sag", "secret", "cat", s.Name}
		}
		createArgs := buildPodmanSecretCreateArgs(newSName, labels)
		if err := opts.PipeCopy(ctx, catArgs, createArgs); err != nil {
			return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, err)
		}
		createdPodman = append(createdPodman, newSName)
	}

	for _, s := range append(awsOwned, awsUnowned...) {
		newSName := renameSecretName(s.Name, opts.Name, opts.Rename, secret.BackendAWSSM, opts.Instance)
		labels := map[string]string{
			"sag.resource": opts.Rename,
			"sag.kind":     kind,
			"sag.role":     s.Role,
			"sag.instance": opts.Instance.Name,
		}
		copyArgs := buildCopyAWSArgs(opts.Instance.Container(), s.Name, newSName, labels)
		if err := opts.PodmanExec(ctx, copyArgs...); err != nil {
			return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, err)
		}
		createdAWS = append(createdAWS, newSName)
	}

	gk := resolveGroupedKeyFromResource(res, cfg)
	if gk != nil {
		g := cfg.Storage.Groups[gk.group]
		if !g.Writable {
			return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys,
				fmt.Errorf("group %s is read-only; cannot rename in a read-only group", gk.group))
		}
		gs := opts.GroupStorage(gk.group)
		if gs == nil {
			return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys,
				fmt.Errorf("no group storage for group %s", gk.group))
		}
		blob, token, readErr := gs.ReadGroup(ctx, gk.item)
		if readErr != nil {
			return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, readErr)
		}
		newKey := opts.Rename + ".conn"
		updatedBlob, blobErr := addGroupKey(blob, opts.Name+".conn", newKey)
		if blobErr != nil {
			return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, blobErr)
		}
		gLabels := map[string]string{"sag.group": gk.group}
		if writeErr := gs.WriteGroup(ctx, gk.item, token, updatedBlob, gLabels); writeErr != nil {
			return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, writeErr)
		}
		addedGroupKeys = append(addedGroupKeys, groupKeyRef{item: gk.item, key: newKey, group: gk.group})
	}

	if err := writeYAMLAtomic(sagYaml, newData); err != nil {
		return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, err)
	}
	fmt.Fprintln(opts.Out, "ok sag.yaml")

	if err := opts.ServiceStart(ctx, opts.Out); err != nil {
		return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, err)
	}
	fmt.Fprintln(opts.Out, "ok sag restarted")

	if testhook.FailCredUpdateServiceStart() {
		return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, errors.New("test hook: fail at step 10"))
	}

	if err := opts.PodmanExec(ctx, "exec", opts.Instance.Container(), "sag", "resource", "test", opts.Rename); err != nil {
		return renameRollback(ctx, opts, snapshot, createdPodman, createdAWS, addedGroupKeys, err)
	}
	fmt.Fprintf(opts.Out, "ok %s\n", opts.Rename)

	if testhook.FailCredUpdateDeleteOld() {
		for _, s := range podmanOwned {
			if !s.Adopted {
				fmt.Fprintf(opts.Out, "warn old secret %s not removed; remove it manually\n", s.Name)
			}
		}
		for _, s := range awsOwned {
			if !s.Adopted {
				fmt.Fprintf(opts.Out, "warn old secret %s not removed; remove it manually\n", s.Name)
			}
		}
	} else {
		for _, s := range podmanOwned {
			if s.Adopted {
				continue
			}
			if err := opts.Backend.Delete(ctx, s.Name); err != nil {
				fmt.Fprintf(opts.Out, "warn old secret %s not removed; remove it manually\n", s.Name)
			}
		}
		for _, s := range awsOwned {
			if s.Adopted {
				continue
			}
			if opts.AWSBackend != nil {
				if err := opts.AWSBackend.Delete(ctx, s.Name); err != nil {
					fmt.Fprintf(opts.Out, "warn old secret %s not removed; remove it manually\n", s.Name)
				}
			}
		}
	}
	for _, s := range podmanOwned {
		if s.Adopted {
			fmt.Fprintf(opts.Out, "warn secret %s is not owned; remove it with: podman secret rm %s\n", s.Name, s.Name)
		}
	}
	for _, s := range awsOwned {
		if s.Adopted {
			fmt.Fprintf(opts.Out, "warn secret %s is not owned; remove it with: aws secretsmanager delete-secret --secret-id %s --force-delete-without-recovery\n", s.Name, s.Name)
		}
	}

	if gk != nil {
		gs := opts.GroupStorage(gk.group)
		if gs != nil {
			editor := secret.NewGroupEditor(gs, gk.group)
			_ = editor.RemoveKey(ctx, gk.item, opts.Name+".conn")
		}
	}

	for _, s := range podmanUnowned {
		fmt.Fprintf(opts.Out, "warn secret %s is not owned; remove it with: podman secret rm %s\n", s.Name, s.Name)
	}
	for _, s := range awsUnowned {
		fmt.Fprintf(opts.Out, "warn secret %s is not owned; remove it with: aws secretsmanager delete-secret --secret-id %s --force-delete-without-recovery\n", s.Name, s.Name)
	}

	fmt.Fprintf(opts.Out, "warn approval record for %s stays under the old name; run sag extension approve %s\n", opts.Name, opts.Rename)
	fmt.Fprintf(opts.Out, "warn audit log entries for %s keep the old resource name\n", opts.Name)
	fmt.Fprintf(opts.Out, "ok %s; SAG restarted\n", opts.Rename)
	return nil
}

type dedicatedSecret struct {
	Name    string
	Backend string
	Role    string
	Adopted bool
}

type groupKeyRef struct {
	item  string
	key   string
	group string
}

func collectDedicatedSecrets(ctx context.Context, name string, cfg *config.Config, opts UpdateOptions) (owned, unowned []dedicatedSecret, err error) {
	res := cfg.Resources[name]
	var referenced []string
	if res.Connection != "" {
		connStr := string(res.Connection)
		if resolveGroupedKeyFromResource(res, cfg) == nil {
			referenced = append(referenced, connStr)
		}
	}
	if res.TLSCA != "" {
		referenced = append(referenced, string(res.TLSCA))
	}

	otherRefs := make(map[string]bool)
	for otherName, otherRes := range cfg.Resources {
		if otherName == name {
			continue
		}
		if otherRes.Connection != "" {
			otherRefs[secretPlainName(string(otherRes.Connection))] = true
		}
		if otherRes.TLSCA != "" {
			otherRefs[secretPlainName(string(otherRes.TLSCA))] = true
		}
	}

	backends := []struct {
		backend    secret.SecureStorage
		backendKey string
	}{
		{backend: opts.Backend, backendKey: secret.BackendPodman},
	}
	if opts.AWSBackend != nil {
		backends = append(backends, struct {
			backend    secret.SecureStorage
			backendKey string
		}{backend: opts.AWSBackend, backendKey: secret.BackendAWSSM})
	}

	referencedPlain := make(map[string]bool, len(referenced))
	for _, ref := range referenced {
		referencedPlain[secretPlainName(ref)] = true
	}

	ownedSet := make(map[string]bool)
	for _, bp := range backends {
		metas, listErr := bp.backend.List(ctx, map[string]string{"sag.resource": name})
		if listErr != nil {
			return nil, nil, listErr
		}
		for _, m := range metas {
			role := m.Labels["sag.role"]
			if role == "" {
				role = "connection"
			}
			ownedSet[m.Name] = true
			ds := dedicatedSecret{Name: m.Name, Backend: bp.backendKey, Role: role}
			if otherRefs[m.Name] {
				unowned = append(unowned, ds)
			} else {
				ds.Adopted = !referencedPlain[m.Name]
				owned = append(owned, ds)
			}
		}
	}

	for _, ref := range referenced {
		if !ownedSet[secretPlainName(ref)] {
			parsed := parseSecretRef(ref)
			if parsed.Name != "" {
				unowned = append(unowned, dedicatedSecret{Name: parsed.Name, Backend: parsed.Backend, Role: "connection"})
			}
		}
	}

	return owned, unowned, nil
}

func secretPlainName(ref string) string {
	if after, ok := strings.CutPrefix(ref, secret.BackendAWSSM+":"); ok {
		return after
	}
	if after, ok := strings.CutPrefix(ref, secret.BackendPodman+":"); ok {
		return after
	}
	return ref
}

func parseSecretRef(ref string) dedicatedSecret {
	if strings.HasPrefix(ref, secret.BackendAWSSM+":") {
		return dedicatedSecret{Name: strings.TrimPrefix(ref, secret.BackendAWSSM+":"), Backend: secret.BackendAWSSM}
	}
	if strings.HasPrefix(ref, secret.BackendPodman+":") {
		return dedicatedSecret{Name: strings.TrimPrefix(ref, secret.BackendPodman+":"), Backend: secret.BackendPodman}
	}
	return dedicatedSecret{}
}

func checkNewDedicatedSecretAbsent(ctx context.Context, s dedicatedSecret, oldResource, newResource string, opts UpdateOptions) error {
	newSName := renameSecretName(s.Name, oldResource, newResource, s.Backend, opts.Instance)
	var backend secret.SecureStorage
	if s.Backend == secret.BackendAWSSM {
		backend = opts.AWSBackend
	} else {
		backend = opts.Backend
	}
	if backend == nil {
		return nil
	}
	_, err := backend.Metadata(ctx, newSName)
	if err == nil {
		return fmt.Errorf("secret %s exists; rename conflict", newSName)
	}
	if errors.Is(err, secret.ErrNotFound) {
		return nil
	}
	return err
}

func renameSecretName(oldName, oldResource, newResource, backend string, inst instance.Names) string {
	if backend == secret.BackendAWSSM {
		prefix := "sag/" + oldResource + "/"
		if strings.HasPrefix(oldName, prefix) {
			suffix := strings.TrimPrefix(oldName, prefix)
			return "sag/" + newResource + "/" + suffix
		}
		return oldName
	}
	prefix := inst.Name + "-res-" + oldResource + "."
	if strings.HasPrefix(oldName, prefix) {
		suffix := strings.TrimPrefix(oldName, prefix)
		return inst.Name + "-res-" + newResource + "." + suffix
	}
	return oldName
}

func splitByBackend(owned, unowned []dedicatedSecret) (podmanOwned, podmanUnowned, awsOwned, awsUnowned []dedicatedSecret) {
	for _, s := range owned {
		if s.Backend == secret.BackendAWSSM {
			awsOwned = append(awsOwned, s)
		} else {
			podmanOwned = append(podmanOwned, s)
		}
	}
	for _, s := range unowned {
		if s.Backend == secret.BackendAWSSM {
			awsUnowned = append(awsUnowned, s)
		} else {
			podmanUnowned = append(podmanUnowned, s)
		}
	}
	return
}

func buildPodmanSecretCreateArgs(newName string, labels map[string]string) []string {
	args := []string{"secret", "create"}
	for k, v := range labels {
		args = append(args, "--label", k+"="+v)
	}
	args = append(args, newName, "-")
	return args
}

func buildCopyAWSArgs(container, oldName, newName string, labels map[string]string) []string {
	args := []string{"exec", container, "sag", "credential", "copy-aws", oldName, newName}
	for k, v := range labels {
		args = append(args, "--label", k+"="+v)
	}
	return args
}

func resolveGroupedKeyFromResource(res config.Resource, cfg *config.Config) *ownedGroupKey {
	if res.Connection == "" {
		return nil
	}
	return resolveGroupedKey(string(res.Connection), cfg)
}

func resolveReadOnlyGroup(res config.Resource, cfg *config.Config) string {
	if res.Connection == "" {
		return ""
	}
	ref := string(res.Connection)
	var itemRef string
	if strings.HasPrefix(ref, secret.BackendAWSSM+":") {
		itemRef = strings.TrimPrefix(ref, secret.BackendAWSSM+":")
	} else {
		itemRef = ref
	}
	item, _, ok := strings.Cut(itemRef, "#")
	if !ok {
		return ""
	}
	for gname, g := range cfg.Storage.Groups {
		if g.Item == item {
			if !g.Writable {
				return gname
			}
			return ""
		}
	}
	return ""
}

func printRenameConfirmInfo(tty *os.File, name string, res config.Resource, owned, unowned []dedicatedSecret) {
	fmt.Fprintf(tty, "resource: %s\n", name)
	fmt.Fprintf(tty, "kind: %s\n", res.Kind)
	fmt.Fprintf(tty, "agents: %s\n", strings.Join(res.Agents, ", "))
	for _, s := range owned {
		fmt.Fprintf(tty, "owned secret: %s\n", s.Name)
	}
	for _, s := range unowned {
		fmt.Fprintf(tty, "unowned secret: %s\n", s.Name)
	}
}

func renameRollback(ctx context.Context, opts UpdateOptions, snapshot []byte, podmanCreated, awsCreated []string, groupKeys []groupKeyRef, cause error) error {
	for _, gk := range groupKeys {
		gs := opts.GroupStorage(gk.group)
		if gs != nil {
			editor := secret.NewGroupEditor(gs, gk.group)
			_ = editor.RemoveKey(ctx, gk.item, gk.key)
		}
	}
	for _, name := range podmanCreated {
		if err := opts.Backend.Delete(ctx, name); err != nil {
			fmt.Fprintf(opts.Err, "warn rollback: delete podman secret %s: %v\n", name, err)
		}
	}
	if opts.AWSBackend != nil {
		for _, name := range awsCreated {
			if err := opts.AWSBackend.Delete(ctx, name); err != nil {
				fmt.Fprintf(opts.Err, "warn rollback: delete aws secret %s: %v\n", name, err)
			}
		}
	}
	if err := restoreYAML(opts.CfgDir, snapshot); err != nil {
		fmt.Fprintf(opts.Err, "fail rollback restore sag.yaml: %v\n", err)
		return cause
	}
	if err := opts.ServiceStart(ctx, opts.Out); err != nil {
		fmt.Fprintln(opts.Out, "fail sag restart failed; run sag service start")
		return cause
	}
	return cause
}

func writeYAMLAtomic(path string, data []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func applyNonRenameChanges(data []byte, name string, opts UpdateOptions) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, errors.New("sag.yaml: unexpected structure")
	}
	root := doc.Content[0]

	resNode := findResourceNode(root, name)
	if resNode == nil {
		return nil, fmt.Errorf("resource %s not found in sag.yaml", name)
	}

	applyFlagChangesToNode(resNode, opts)

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func applyRenameChanges(data []byte, oldName, newName string, opts UpdateOptions) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, errors.New("sag.yaml: unexpected structure")
	}
	root := doc.Content[0]

	resourcesNode := findMappingValue(root, "resources")
	if resourcesNode == nil {
		return nil, errors.New("sag.yaml: no resources section")
	}

	resNode := findMappingEntry(resourcesNode, oldName)
	if resNode == nil {
		return nil, fmt.Errorf("resource %s not found in sag.yaml", oldName)
	}

	rewriteConnectionRefs(resNode, oldName, newName)
	applyFlagChangesToNode(resNode, opts)
	renameKey(resourcesNode, oldName, newName)

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func findMappingValue(root *yaml.Node, key string) *yaml.Node {
	if root.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return root.Content[i+1]
		}
	}
	return nil
}

func findMappingEntry(m *yaml.Node, key string) *yaml.Node {
	if m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func findResourceNode(root *yaml.Node, name string) *yaml.Node {
	resourcesNode := findMappingValue(root, "resources")
	if resourcesNode == nil {
		return nil
	}
	return findMappingEntry(resourcesNode, name)
}

func applyFlagChangesToNode(resNode *yaml.Node, opts UpdateOptions) {
	if opts.Via != "" {
		setYAMLSequenceField(resNode, "via", []string{opts.Via})
	} else if opts.NoVia {
		setYAMLSequenceField(resNode, "via", nil)
	}
	if opts.HasAgents {
		setYAMLSequenceField(resNode, "agents", opts.Agents)
	}
	if opts.HasDesc {
		setYAMLStringField(resNode, "description", opts.Description)
	}
}

func setYAMLStringField(resNode *yaml.Node, key, value string) {
	if resNode.Kind != yaml.MappingNode {
		return
	}
	valNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
	for i := 0; i+1 < len(resNode.Content); i += 2 {
		if resNode.Content[i].Value == key {
			resNode.Content[i+1] = valNode
			return
		}
	}
	if value == "" {
		return
	}
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	resNode.Content = append(resNode.Content, keyNode, valNode)
}

func setYAMLSequenceField(resNode *yaml.Node, key string, values []string) {
	if resNode.Kind != yaml.MappingNode {
		return
	}
	seqNode := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, v := range values {
		seqNode.Content = append(seqNode.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v})
	}
	for i := 0; i+1 < len(resNode.Content); i += 2 {
		if resNode.Content[i].Value == key {
			resNode.Content[i+1] = seqNode
			return
		}
	}
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	resNode.Content = append(resNode.Content, keyNode, seqNode)
}

func rewriteConnectionRefs(resNode *yaml.Node, oldName, newName string) {
	if resNode.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(resNode.Content); i += 2 {
		k := resNode.Content[i].Value
		v := resNode.Content[i+1]
		if k == "connection" || k == "tls_ca" {
			v.Value = rewriteRef(v.Value, oldName, newName)
		}
	}
}

func rewriteRef(ref, oldName, newName string) string {
	if strings.HasPrefix(ref, "secret:sag-res-"+oldName+".") {
		suffix := strings.TrimPrefix(ref, "secret:sag-res-"+oldName+".")
		return "secret:sag-res-" + newName + "." + suffix
	}
	if strings.HasPrefix(ref, "aws-sm:sag/"+oldName+"/") {
		suffix := strings.TrimPrefix(ref, "aws-sm:sag/"+oldName+"/")
		return "aws-sm:sag/" + newName + "/" + suffix
	}
	sep := "#" + oldName + ".conn"
	if idx := strings.LastIndex(ref, sep); idx >= 0 {
		return ref[:idx] + "#" + newName + ".conn"
	}
	return ref
}

func renameKey(m *yaml.Node, oldKey, newKey string) {
	if m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == oldKey {
			m.Content[i].Value = newKey
			return
		}
	}
}

func addGroupKey(blob []byte, oldKey, newKey string) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(blob, &m); err != nil {
		return nil, fmt.Errorf("parse group blob: %w", err)
	}
	v, ok := m[oldKey]
	if !ok {
		return nil, fmt.Errorf("group key %s not found", oldKey)
	}
	m[newKey] = v
	out, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("marshal group blob: %w", err)
	}
	return out, nil
}
