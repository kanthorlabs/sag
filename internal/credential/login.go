package credential

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/kanthorlabs/sag/internal/config"
)

func RegisterLogin(_ context.Context, key string, argv []string, cfgDir string) error {
	if err := validateLoginKey(key); err != nil {
		return err
	}
	sagYaml := filepath.Join(cfgDir, "sag.yaml")
	snapshot, err := snapshotYAML(cfgDir)
	if err != nil {
		return err
	}
	if err := setLoginEntry(sagYaml, key, argv); err != nil {
		return err
	}
	if _, err := config.Load(sagYaml); err != nil {
		if restoreErr := restoreYAML(cfgDir, snapshot); restoreErr != nil {
			return fmt.Errorf("validate: %w; restore: %v", err, restoreErr)
		}
		return err
	}
	return nil
}

func RemoveLogin(_ context.Context, key string, cfgDir string) error {
	sagYaml := filepath.Join(cfgDir, "sag.yaml")
	return deleteLoginEntry(sagYaml, key)
}

func RemoveLoginIfUnused(_ context.Context, profile string, cfgDir string) error {
	cfg, err := loadSAGConfig(cfgDir)
	if err != nil {
		return err
	}
	for _, dep := range cfg.Dependencies {
		if dep.Profile == profile {
			return nil
		}
	}
	key := "aws/" + profile
	if _, ok := cfg.Logins[key]; !ok {
		return nil
	}
	return deleteLoginEntry(filepath.Join(cfgDir, "sag.yaml"), key)
}

func validateLoginKey(key string) error {
	idx := strings.Index(key, "/")
	if idx < 0 {
		return fmt.Errorf("login key must be <provider>/<profile>")
	}
	provider := key[:idx]
	if provider != "aws" {
		return fmt.Errorf("unknown provider %s", provider)
	}
	return nil
}

func setLoginEntry(sagYaml, key string, argv []string) error {
	data, err := os.ReadFile(sagYaml)
	if err != nil {
		return fmt.Errorf("read sag.yaml: %w", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parse sag.yaml: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("sag.yaml: unexpected structure")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("sag.yaml: root is not a mapping")
	}

	cmdNode := buildCommandNode(argv)
	entryNode := buildLoginEntryNode(cmdNode)
	ensureLoginEntry(root, key, entryNode)

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("marshal sag.yaml: %w", err)
	}
	tmp := sagYaml + ".new"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return fmt.Errorf("write sag.yaml.new: %w", err)
	}
	if err := os.Rename(tmp, sagYaml); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename sag.yaml.new: %w", err)
	}
	return nil
}

func deleteLoginEntry(sagYaml, key string) error {
	data, err := os.ReadFile(sagYaml)
	if err != nil {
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
	if !deleteFromMapping(root, "logins", key) {
		return nil
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("marshal sag.yaml: %w", err)
	}
	tmp := sagYaml + ".new"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return fmt.Errorf("write sag.yaml.new: %w", err)
	}
	if err := os.Rename(tmp, sagYaml); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename sag.yaml.new: %w", err)
	}
	return nil
}

func buildCommandNode(argv []string) *yaml.Node {
	seqNode := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, arg := range argv {
		seqNode.Content = append(seqNode.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: arg})
	}
	return seqNode
}

func buildLoginEntryNode(cmdNode *yaml.Node) *yaml.Node {
	entryNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	entryNode.Content = []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "command"},
		cmdNode,
	}
	return entryNode
}

func ensureLoginEntry(root *yaml.Node, key string, entryNode *yaml.Node) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "logins" {
			continue
		}
		m := root.Content[i+1]
		if m.Kind != yaml.MappingNode {
			m.Kind = yaml.MappingNode
			m.Tag = "!!map"
			m.Value = ""
			m.Style = 0
			m.Content = nil
		}
		for j := 0; j+1 < len(m.Content); j += 2 {
			if m.Content[j].Value == key {
				m.Content[j+1] = entryNode
				return
			}
		}
		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
		m.Content = append(m.Content, keyNode, entryNode)
		return
	}
	loginsMap := &yaml.Node{
		Kind:    yaml.MappingNode,
		Tag:     "!!map",
		Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, entryNode},
	}
	loginsKey := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "logins"}
	root.Content = append(root.Content, loginsKey, loginsMap)
}
