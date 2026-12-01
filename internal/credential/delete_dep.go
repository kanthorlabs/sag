package credential

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/secret"
)

type DeleteDepOptions struct {
	CfgDir   string
	Backend  secret.SecureStorage
	Instance instance.Names
	Out      io.Writer
	Err      io.Writer
}

func resolveDeleteDepInstance(opts DeleteDepOptions) instance.Names {
	if opts.Instance.Name == "" {
		return instance.Default()
	}
	return opts.Instance
}

func DeleteDependency(ctx context.Context, name string, tty *os.File, opts DeleteDepOptions) error {
	cfg, err := loadSAGConfig(opts.CfgDir)
	if err != nil {
		return err
	}

	dep, exists := cfg.Dependencies[name]
	if !exists {
		return fmt.Errorf("dependency %s not found", name)
	}
	profile := dep.Profile

	var inUseBy []string
	for resName, r := range cfg.Resources {
		if slices.Contains(r.Via, name) {
			inUseBy = append(inUseBy, resName)
		}
	}
	slices.Sort(inUseBy)

	if len(inUseBy) > 0 {
		return fmt.Errorf("dependency %s: in use by resource %s; delete those resources first",
			name, strings.Join(inUseBy, ", "))
	}

	fmt.Fprintf(tty, "dependency: %s\n", name)
	fmt.Fprintf(tty, "type the dependency name to confirm deletion: ")
	typed, err := readConfirmLine(tty)
	if err != nil {
		return fmt.Errorf("read confirmation: %w", err)
	}
	if typed != name {
		return ErrDeleteWrongName
	}

	sagYaml := filepath.Join(opts.CfgDir, "sag.yaml")
	snapshot, err := snapshotYAML(opts.CfgDir)
	if err != nil {
		return err
	}

	if err := removeDependencyFromYAML(sagYaml, name); err != nil {
		return err
	}

	depSecretName := resolveDeleteDepInstance(opts).DepSecret(name)
	if err := opts.Backend.Delete(ctx, depSecretName); err != nil {
		if err2 := restoreYAML(opts.CfgDir, snapshot); err2 != nil {
			fmt.Fprintf(opts.Err, "warn rollback yaml: %v\n", err2)
		}
		return fmt.Errorf("delete secret %s: %w", depSecretName, err)
	}

	if err := RemoveLoginIfUnused(ctx, profile, opts.CfgDir); err != nil {
		fmt.Fprintf(opts.Err, "warn remove login entry: %v\n", err)
	}

	fmt.Fprintf(opts.Out, "ok dependency %s deleted\n", name)
	return nil
}

func removeDependencyFromYAML(sagYaml, name string) error {
	data, err := os.ReadFile(sagYaml)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read sag.yaml: %w", err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse sag.yaml: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}

	if !deleteFromMapping(root, "dependencies", name) {
		return nil
	}

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("marshal sag.yaml: %w", err)
	}

	if _, err := config.Parse(out); err != nil {
		return fmt.Errorf("validate sag.yaml: %w", err)
	}

	tmp := sagYaml + ".new"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return fmt.Errorf("write sag.yaml.new: %w", err)
	}
	if err := os.Rename(tmp, sagYaml); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename sag.yaml.new: %w", err)
	}
	return nil
}
