//go:build devxe2e

package devx_test

import (
	"bytes"
	"os"
	"strconv"
	"testing"

	"go.yaml.in/yaml/v3"
)

type storageGroup struct {
	backend  string
	item     string
	writable bool
}

func addStorageGroup(t *testing.T, sagYAMLPath, name string, g storageGroup) {
	t.Helper()
	doc := readSAGYAMLNode(t, sagYAMLPath)
	storage := mappingChild(doc, "storage")
	groups := mappingChild(storage, "groups")
	deleteMappingKey(groups, name)
	entry := &yaml.Node{Kind: yaml.MappingNode}
	appendScalarPair(entry, "backend", g.backend)
	appendScalarPair(entry, "item", g.item)
	appendScalarPair(entry, "writable", strconv.FormatBool(g.writable))
	groups.Content = append(groups.Content, scalarNode(name), entry)
	writeSAGYAMLNode(t, sagYAMLPath, doc)
}

func removeStorageGroup(t *testing.T, sagYAMLPath, name string) {
	t.Helper()
	if _, err := os.Stat(sagYAMLPath); err != nil {
		return
	}
	doc := readSAGYAMLNode(t, sagYAMLPath)
	storage := findMappingValue(doc, "storage")
	if storage == nil {
		return
	}
	groups := findMappingValue(storage, "groups")
	if groups == nil {
		return
	}
	deleteMappingKey(groups, name)
	if len(groups.Content) == 0 {
		deleteMappingKey(storage, "groups")
	}
	if len(storage.Content) == 0 {
		deleteMappingKey(doc, "storage")
	}
	writeSAGYAMLNode(t, sagYAMLPath, doc)
}

func readSAGYAMLNode(t *testing.T, sagYAMLPath string) *yaml.Node {
	t.Helper()
	data, err := os.ReadFile(sagYAMLPath)
	if err != nil {
		t.Fatalf("read sag.yaml: %v", err)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		t.Fatalf("parse sag.yaml: %v", err)
	}
	if len(root.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode}
	}
	return root.Content[0]
}

func writeSAGYAMLNode(t *testing.T, sagYAMLPath string, doc *yaml.Node) {
	t.Helper()
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{doc}}); err != nil {
		t.Fatalf("encode sag.yaml: %v", err)
	}
	if err := enc.Close(); err != nil {
		t.Fatalf("encode sag.yaml: %v", err)
	}
	if err := os.WriteFile(sagYAMLPath, out.Bytes(), 0o600); err != nil {
		t.Fatalf("write sag.yaml: %v", err)
	}
}

func findMappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func mappingChild(m *yaml.Node, key string) *yaml.Node {
	if v := findMappingValue(m, key); v != nil && v.Kind == yaml.MappingNode {
		return v
	}
	deleteMappingKey(m, key)
	child := &yaml.Node{Kind: yaml.MappingNode}
	m.Content = append(m.Content, scalarNode(key), child)
	return child
}

func deleteMappingKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

func appendScalarPair(m *yaml.Node, key, value string) {
	m.Content = append(m.Content, scalarNode(key), scalarNode(value))
}

func scalarNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: value}
}

func resourceInSAGYAML(t *testing.T, sagYAMLPath, name string) bool {
	t.Helper()
	if _, err := os.Stat(sagYAMLPath); err != nil {
		return false
	}
	resources := findMappingValue(readSAGYAMLNode(t, sagYAMLPath), "resources")
	return resources != nil && findMappingValue(resources, name) != nil
}
