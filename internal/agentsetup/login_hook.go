package agentsetup

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/stepline"
)

const loginHookCommand = "sag credential refresh --expired --quiet"
const loginHookMarker = "// managed by sag agent setup"

func instanceLoginHookCommand(opts Options) string {
	if opts.inst().IsDefault() {
		return loginHookCommand
	}
	return "SAG_CONFIG_DIR='" + strings.ReplaceAll(opts.CfgDir, "'", `'\''`) + "' " + loginHookCommand
}

func installLoginHookClaudeCode(opts Options, paths HarnessPaths) error {
	preToolUseMatcher := opts.inst().AllowPattern()
	hookCommand := instanceLoginHookCommand(opts)
	out := stepline.New(agentOut)
	settingsPath := paths.SettingsFile
	if settingsPath == "" {
		return nil
	}

	ssPresent, err := loginHookClaudeCodePresent(settingsPath, hookCommand)
	if err != nil {
		return err
	}
	ptuPresent := loginHookPreToolUsePresent(settingsPath, preToolUseMatcher, hookCommand)

	if ssPresent && ptuPresent {
		out.Line(stepline.StatusOK, "login-hook claude-code", "")
		return nil
	}

	if opts.LoginHook != "yes" {
		if opts.LoginHook == "no" {
			out.Line(stepline.StatusSkip, "login-hook claude-code", "")
		}
		return nil
	}

	if !ssPresent {
		entry := map[string]any{
			"hooks": []any{
				map[string]any{
					"type":    "command",
					"command": hookCommand,
					"timeout": 300,
				},
			},
		}

		data, err := os.ReadFile(settingsPath)
		if err != nil && !os.IsNotExist(err) {
			return err
		}

		top := map[string]json.RawMessage{}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &top); err != nil {
				return fmt.Errorf("parse %s: %w", settingsPath, err)
			}
		}

		var sessions []json.RawMessage
		if hookRaw, ok := top["hooks"]; ok {
			var hooks map[string]json.RawMessage
			if err := json.Unmarshal(hookRaw, &hooks); err == nil {
				if ssRaw, ok := hooks["SessionStart"]; ok {
					_ = json.Unmarshal(ssRaw, &sessions)
				}
			}
		}

		entryRaw, err := marshalNoEscape(entry)
		if err != nil {
			return err
		}
		sessions = append(sessions, entryRaw)

		if err := writeJSONFn(settingsPath, []string{"hooks", "SessionStart"}, sessions); err != nil {
			return err
		}
	}

	if !ptuPresent {
		ptuEntry := map[string]any{
			"matcher": preToolUseMatcher,
			"hooks": []any{
				map[string]any{
					"type":    "command",
					"command": hookCommand,
					"timeout": 300,
				},
			},
		}

		data, err := os.ReadFile(settingsPath)
		if err != nil && !os.IsNotExist(err) {
			return err
		}

		top := map[string]json.RawMessage{}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &top); err != nil {
				return fmt.Errorf("parse %s: %w", settingsPath, err)
			}
		}

		var preToolUse []json.RawMessage
		if hookRaw, ok := top["hooks"]; ok {
			var hooks map[string]json.RawMessage
			if err := json.Unmarshal(hookRaw, &hooks); err == nil {
				if ptuRaw, ok := hooks["PreToolUse"]; ok {
					_ = json.Unmarshal(ptuRaw, &preToolUse)
				}
			}
		}

		ptuEntryRaw, err := marshalNoEscape(ptuEntry)
		if err != nil {
			return err
		}
		preToolUse = append(preToolUse, ptuEntryRaw)

		if err := writeJSONFn(settingsPath, []string{"hooks", "PreToolUse"}, preToolUse); err != nil {
			return err
		}
	}

	out.Line(stepline.StatusOK, "login-hook claude-code", "")
	return nil
}

func loginHookClaudeCodePresent(settingsPath, command string) (bool, error) {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return false, nil
	}
	var top struct {
		Hooks struct {
			SessionStart []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"SessionStart"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return false, nil
	}
	for _, matcher := range top.Hooks.SessionStart {
		for _, h := range matcher.Hooks {
			if h.Command == command {
				return true, nil
			}
		}
	}
	return false, nil
}

func loginHookPreToolUsePresent(settingsPath, matcher, command string) bool {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return false
	}
	var top struct {
		Hooks struct {
			PreToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return false
	}
	for _, m := range top.Hooks.PreToolUse {
		if m.Matcher != matcher {
			continue
		}
		for _, h := range m.Hooks {
			if h.Command == command {
				return true
			}
		}
	}
	return false
}

func installLoginHookPi(opts Options, paths HarnessPaths) error {
	out := stepline.New(agentOut)
	extDir := filepath.Join(paths.Dir, "extensions")
	loginFile := piLoginFile(paths.Dir, opts.inst())

	mode := fs.FileMode(0o600)
	if info, err := os.Stat(loginFile); err == nil {
		line1, lineErr := readFirstLine(loginFile)
		if lineErr != nil {
			return lineErr
		}
		if line1 != loginHookMarker {
			return fmt.Errorf("fail %s in %s has another form; remove it", filepath.Base(loginFile), loginFile)
		}
		mode = info.Mode()
	}

	if opts.LoginHook != "yes" {
		if opts.LoginHook == "no" {
			out.Line(stepline.StatusSkip, "login-hook pi", "")
		}
		return nil
	}

	if err := os.MkdirAll(extDir, 0o700); err != nil {
		return fmt.Errorf("create extensions dir: %w", err)
	}

	content, err := piLoginContent(opts)
	if err != nil {
		return err
	}
	if err := os.WriteFile(loginFile, content, mode); err != nil {
		return err
	}
	out.Line(stepline.StatusOK, "login-hook pi", "")
	return nil
}

const piLoginConfigDirLine = `const configDir = "";`

func piLoginFile(harnessDir string, inst instance.Names) string {
	return filepath.Join(harnessDir, "extensions", inst.Name+"-login.ts")
}

func piLoginContent(opts Options) ([]byte, error) {
	if opts.inst().IsDefault() {
		return sagLoginTS, nil
	}
	dir, err := json.Marshal(opts.CfgDir)
	if err != nil {
		return nil, err
	}
	content := strings.Replace(string(sagLoginTS), piLoginConfigDirLine, "const configDir = "+string(dir)+";", 1)
	if content == string(sagLoginTS) {
		return nil, fmt.Errorf("pi login hook template has no configDir line")
	}
	return []byte(content), nil
}
