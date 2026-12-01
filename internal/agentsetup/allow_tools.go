package agentsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/hoststate"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/mcpserver"
	"github.com/kanthorlabs/sag/internal/stepline"
)

func instanceAllowTools(inst instance.Names) []string {
	return mcpToolRules(inst.MCPServerKey(), mcpserver.ToolNames())
}

func mcpToolRules(serverKey string, tools []string) []string {
	rules := make([]string, 0, len(tools))
	for _, tool := range tools {
		rules = append(rules, "mcp__"+serverKey+"__"+tool)
	}
	return rules
}

func applyAllowTools(_ context.Context, opts Options, dir string) error {
	out := stepline.New(agentOut)
	if opts.Harness != HarnessClaudeCode {
		return nil
	}
	allowTools := instanceAllowTools(opts.inst())
	settingsPath := filepath.Join(dir, "settings.json")
	current, err := readAllowTools(settingsPath)
	if err != nil {
		return err
	}
	next := appendMissingRules(current, allowTools)
	if len(next) == len(current) {
		out.Line(stepline.StatusOK, "allow-tools", "")
		return nil
	}
	if opts.AllowTools != "yes" {
		out.Line(stepline.StatusSkip, "allow-tools", "")
		return nil
	}
	if err := writeJSONFn(settingsPath, []string{"permissions", "allow"}, next); err != nil {
		return err
	}
	out.Line(stepline.StatusOK, "allow-tools", "")
	return nil
}

func readAllowTools(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var top struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return top.Permissions.Allow, nil
}

func saveAnswerAllowTools(answersPath, settingsFile, val string) {
	var a hoststate.Answers
	data, err := os.ReadFile(answersPath)
	if err == nil {
		_ = json.Unmarshal(data, &a)
	}
	if a.AllowTools == nil {
		a.AllowTools = map[string]string{}
	}
	a.AllowTools[settingsFile] = val
	raw, err := json.Marshal(a)
	if err != nil {
		return
	}
	_ = os.WriteFile(answersPath, raw, 0o600)
}
