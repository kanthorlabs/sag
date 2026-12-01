package agentsetup

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"testing"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/mcpserver"
	"github.com/kanthorlabs/sag/internal/sql"
)

func TestSkillMarker(t *testing.T) {
	marker := []byte("<!-- managed by sag agent setup -->")
	if !bytes.Contains(skillMD, marker) {
		t.Errorf("SKILL.md missing marker %q", marker)
	}
}

func TestDXAC49_SkillNamesToolsAndCodes(t *testing.T) {
	toolNames := []string{
		"mcp__sag__" + mcpserver.ListResourcesName,
		"mcp__sag__" + sql.CapabilityName + "_" + sql.OperationListTables,
		"mcp__sag__" + sql.CapabilityName + "_" + sql.OperationDescribeTable,
		"mcp__sag__" + sql.CapabilityName + "_" + sql.OperationQuery,
	}
	for _, name := range toolNames {
		if !bytes.Contains(skillMD, []byte(name)) {
			t.Errorf("SKILL.md missing tool name %q", name)
		}
	}

	errorCodes := []core.Code{
		core.CodeUnauthenticated,
		core.CodeNotFound,
		core.CodeInvalidArgument,
		core.CodeQueryRejected,
		core.CodeTimeout,
		core.CodeRateLimited,
		core.CodeResourceUnavailable,
		core.CodeUpstreamError,
		core.CodeInternal,
	}
	for _, code := range errorCodes {
		needle := []byte("`" + string(code) + "`")
		if !bytes.Contains(skillMD, needle) {
			t.Errorf("SKILL.md missing error code backtick form %s", needle)
		}
	}
}

func TestSkillDefaultByteIdentical(t *testing.T) {
	content := buildSkillContent("claude-code", instance.Default())
	if !bytes.Equal(content, buildSkillContent("claude-code", instance.Names{})) {
		t.Error("default name via zero Names differs from explicit Default()")
	}
	wantToolNames := []string{
		"mcp__sag__" + mcpserver.ListResourcesName,
		"mcp__sag__" + sql.CapabilityName + "_" + sql.OperationListTables,
		"mcp__sag__" + sql.CapabilityName + "_" + sql.OperationDescribeTable,
		"mcp__sag__" + sql.CapabilityName + "_" + sql.OperationQuery,
	}
	for _, name := range wantToolNames {
		if !bytes.Contains(content, []byte(name)) {
			t.Errorf("default skill content missing tool name %q", name)
		}
	}
	if !bytes.Contains(content, []byte("name: sag")) {
		t.Error("default skill content missing 'name: sag'")
	}
}

func TestSkillNonDefaultInstanceReplacesNames(t *testing.T) {
	inst := instance.Names{Name: "sag-e2e", Port: 9443, Image: instance.DefaultImage}
	content := buildSkillContent("claude-code", inst)
	wantToolNames := []string{
		"mcp__sag-e2e__" + mcpserver.ListResourcesName,
		"mcp__sag-e2e__" + sql.CapabilityName + "_" + sql.OperationListTables,
		"mcp__sag-e2e__" + sql.CapabilityName + "_" + sql.OperationDescribeTable,
		"mcp__sag-e2e__" + sql.CapabilityName + "_" + sql.OperationQuery,
	}
	for _, name := range wantToolNames {
		if !bytes.Contains(content, []byte(name)) {
			t.Errorf("non-default skill content missing tool name %q", name)
		}
	}
	if bytes.Contains(content, []byte("mcp__sag__")) {
		t.Error("non-default skill content still contains mcp__sag__")
	}
	if !bytes.Contains(content, []byte("name: sag-e2e")) {
		t.Error("non-default skill content missing 'name: sag-e2e'")
	}
	if bytes.Contains(content, []byte("name: sag\n")) {
		t.Error("non-default skill content still contains 'name: sag'")
	}
}

func TestEmbedExcludesTestFile(t *testing.T) {
	src, err := os.ReadFile("agentsetup.go")
	if err != nil {
		t.Fatalf("read agentsetup.go: %v", err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "agentsetup.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse agentsetup.go: %v", err)
	}
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if bytes.Contains([]byte(c.Text), []byte(".test.ts")) {
				t.Errorf("go:embed in agentsetup.go references a test file: %s", c.Text)
			}
		}
	}
	if bytes.Contains(skillMD, []byte("node:test")) {
		t.Error("skillMD embedded content contains node:test (looks like a test file)")
	}
	if bytes.Contains(sagGuardTS, []byte("node:test")) {
		t.Error("sagGuardTS embedded content contains node:test (looks like a test file)")
	}
}
