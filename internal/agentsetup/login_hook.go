package agentsetup

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/stepline"
)

const loginHookCommand = "sag credential refresh --expired --quiet"
const loginHookMarker = "// managed by sag agent setup"

func installLoginHookClaudeCode(opts Options, paths HarnessPaths) error {
	out := stepline.New(agentOut)
	settingsPath := paths.SettingsFile
	if settingsPath == "" {
		return nil
	}

	present, err := loginHookClaudeCodePresent(settingsPath)
	if err != nil {
		return err
	}
	if present {
		out.Line(stepline.StatusOK, "login-hook claude-code", "")
		return nil
	}
	if opts.LoginHook != "yes" {
		if opts.LoginHook == "no" {
			out.Line(stepline.StatusSkip, "login-hook claude-code", "")
		}
		return nil
	}

	entry := map[string]any{
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": loginHookCommand,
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
	out.Line(stepline.StatusOK, "login-hook claude-code", "")
	return nil
}

func loginHookClaudeCodePresent(settingsPath string) (bool, error) {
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
			if h.Command == loginHookCommand {
				return true, nil
			}
		}
	}
	return false, nil
}

func installLoginHookPi(opts Options, paths HarnessPaths) error {
	out := stepline.New(agentOut)
	extDir := filepath.Join(paths.Dir, "extensions")
	loginFile := filepath.Join(extDir, "sag-login.ts")

	mode := fs.FileMode(0o600)
	if info, err := os.Stat(loginFile); err == nil {
		line1, lineErr := readFirstLine(loginFile)
		if lineErr != nil {
			return lineErr
		}
		if line1 != loginHookMarker {
			return fmt.Errorf("fail sag-login.ts in %s has another form; remove it", loginFile)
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

	if err := os.WriteFile(loginFile, sagLoginTS, mode); err != nil {
		return err
	}
	out.Line(stepline.StatusOK, "login-hook pi", "")
	return nil
}
