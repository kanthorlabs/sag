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
const loginHookSessionStartSuffix = " --detach"
const loginHookSessionStartTimeout = 30
const loginHookPreToolUseTimeout = 150
const loginHookMarker = "// managed by sag agent setup"

func instanceLoginHookCommand(opts Options) string {
	if opts.inst().IsDefault() {
		return loginHookCommand
	}
	return "SAG_CONFIG_DIR='" + strings.ReplaceAll(opts.CfgDir, "'", `'\''`) + "' " + loginHookCommand
}

func instanceLoginHookSessionStartCommand(opts Options) string {
	return instanceLoginHookCommand(opts) + loginHookSessionStartSuffix
}

type hookEntryStatus int

const (
	hookEntryAbsent hookEntryStatus = iota
	hookEntryNeedsUpgrade
	hookEntryUpToDate
)

func sessionStartStatus(settingsPath, oldCmd, newCmd string) hookEntryStatus {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return hookEntryAbsent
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
		return hookEntryAbsent
	}
	for _, matcher := range top.Hooks.SessionStart {
		for _, h := range matcher.Hooks {
			if h.Command == newCmd {
				return hookEntryUpToDate
			}
			if h.Command == oldCmd {
				return hookEntryNeedsUpgrade
			}
		}
	}
	return hookEntryAbsent
}

func preToolUseStatus(settingsPath, matcher, cmd string, newTimeout int) hookEntryStatus {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return hookEntryAbsent
	}
	var top struct {
		Hooks struct {
			PreToolUse []struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Command string `json:"command"`
					Timeout int    `json:"timeout"`
				} `json:"hooks"`
			} `json:"PreToolUse"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return hookEntryAbsent
	}
	for _, m := range top.Hooks.PreToolUse {
		if m.Matcher != matcher {
			continue
		}
		for _, h := range m.Hooks {
			if h.Command == cmd {
				if h.Timeout == newTimeout {
					return hookEntryUpToDate
				}
				return hookEntryNeedsUpgrade
			}
		}
	}
	return hookEntryAbsent
}

func installLoginHookClaudeCode(opts Options, paths HarnessPaths) error {
	preToolUseMatcher := opts.inst().AllowPattern()
	oldCmd := instanceLoginHookCommand(opts)
	newSSCmd := instanceLoginHookSessionStartCommand(opts)
	out := stepline.New(agentOut)
	settingsPath := paths.SettingsFile
	if settingsPath == "" {
		return nil
	}

	ssStatus := sessionStartStatus(settingsPath, oldCmd, newSSCmd)
	ptuStatus := preToolUseStatus(settingsPath, preToolUseMatcher, oldCmd, loginHookPreToolUseTimeout)

	if ssStatus == hookEntryUpToDate && ptuStatus == hookEntryUpToDate {
		out.Line(stepline.StatusOK, "login-hook claude-code", "")
		return nil
	}

	if opts.LoginHook != "yes" {
		if opts.LoginHook == "no" {
			out.Line(stepline.StatusSkip, "login-hook claude-code", "")
		}
		return nil
	}

	switch ssStatus {
	case hookEntryAbsent:
		if err := addSessionStart(settingsPath, newSSCmd, loginHookSessionStartTimeout); err != nil {
			return err
		}
	case hookEntryNeedsUpgrade:
		if err := upgradeSessionStart(settingsPath, oldCmd, newSSCmd, loginHookSessionStartTimeout); err != nil {
			return err
		}
	}

	switch ptuStatus {
	case hookEntryAbsent:
		if err := addPreToolUse(settingsPath, preToolUseMatcher, oldCmd, loginHookPreToolUseTimeout); err != nil {
			return err
		}
	case hookEntryNeedsUpgrade:
		if err := upgradePreToolUseTimeout(settingsPath, preToolUseMatcher, oldCmd, loginHookPreToolUseTimeout); err != nil {
			return err
		}
	}

	out.Line(stepline.StatusOK, "login-hook claude-code", "")
	return nil
}

func readSessionsRaw(settingsPath string) (map[string]json.RawMessage, []json.RawMessage, error) {
	data, err := os.ReadFile(settingsPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, nil, err
	}
	top := map[string]json.RawMessage{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &top); err != nil {
			return nil, nil, fmt.Errorf("parse %s: %w", settingsPath, err)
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
	return top, sessions, nil
}

func addSessionStart(settingsPath, cmd string, timeout int) error {
	entry := map[string]any{
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": cmd,
				"timeout": timeout,
			},
		},
	}
	_, sessions, err := readSessionsRaw(settingsPath)
	if err != nil {
		return err
	}
	entryRaw, err := marshalNoEscape(entry)
	if err != nil {
		return err
	}
	sessions = append(sessions, entryRaw)
	return writeJSONFn(settingsPath, []string{"hooks", "SessionStart"}, sessions)
}

func upgradeSessionStart(settingsPath, oldCmd, newCmd string, timeout int) error {
	_, sessions, err := readSessionsRaw(settingsPath)
	if err != nil {
		return err
	}

	newHook := map[string]any{
		"type":    "command",
		"command": newCmd,
		"timeout": timeout,
	}

	var updated []json.RawMessage
	for _, matcherRaw := range sessions {
		var matcherObj struct {
			Hooks []json.RawMessage `json:"hooks"`
		}
		var full map[string]json.RawMessage
		if err := json.Unmarshal(matcherRaw, &full); err != nil {
			updated = append(updated, matcherRaw)
			continue
		}
		if hooksRaw, ok := full["hooks"]; ok {
			_ = json.Unmarshal(hooksRaw, &matcherObj.Hooks)
		}

		changed := false
		var newHooks []json.RawMessage
		for _, hookRaw := range matcherObj.Hooks {
			var h struct {
				Command string `json:"command"`
			}
			_ = json.Unmarshal(hookRaw, &h)
			if h.Command == oldCmd {
				replaced, err := marshalNoEscape(newHook)
				if err != nil {
					return err
				}
				newHooks = append(newHooks, replaced)
				changed = true
			} else {
				newHooks = append(newHooks, hookRaw)
			}
		}

		if !changed {
			updated = append(updated, matcherRaw)
			continue
		}

		full["hooks"], err = marshalNoEscape(newHooks)
		if err != nil {
			return err
		}
		rebuilt, err := marshalNoEscape(full)
		if err != nil {
			return err
		}
		updated = append(updated, rebuilt)
	}

	return writeJSONFn(settingsPath, []string{"hooks", "SessionStart"}, updated)
}

func readPreToolUseRaw(settingsPath string) ([]json.RawMessage, error) {
	data, err := os.ReadFile(settingsPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	top := map[string]json.RawMessage{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &top); err != nil {
			return nil, fmt.Errorf("parse %s: %w", settingsPath, err)
		}
	}
	var ptu []json.RawMessage
	if hookRaw, ok := top["hooks"]; ok {
		var hooks map[string]json.RawMessage
		if err := json.Unmarshal(hookRaw, &hooks); err == nil {
			if ptuRaw, ok := hooks["PreToolUse"]; ok {
				_ = json.Unmarshal(ptuRaw, &ptu)
			}
		}
	}
	return ptu, nil
}

func addPreToolUse(settingsPath, matcher, cmd string, timeout int) error {
	ptuEntry := map[string]any{
		"matcher": matcher,
		"hooks": []any{
			map[string]any{
				"type":    "command",
				"command": cmd,
				"timeout": timeout,
			},
		},
	}
	preToolUse, err := readPreToolUseRaw(settingsPath)
	if err != nil {
		return err
	}
	entryRaw, err := marshalNoEscape(ptuEntry)
	if err != nil {
		return err
	}
	preToolUse = append(preToolUse, entryRaw)
	return writeJSONFn(settingsPath, []string{"hooks", "PreToolUse"}, preToolUse)
}

func upgradePreToolUseTimeout(settingsPath, matcher, cmd string, newTimeout int) error {
	preToolUse, err := readPreToolUseRaw(settingsPath)
	if err != nil {
		return err
	}

	var updated []json.RawMessage
	for _, entryRaw := range preToolUse {
		var full map[string]json.RawMessage
		if err := json.Unmarshal(entryRaw, &full); err != nil {
			updated = append(updated, entryRaw)
			continue
		}

		var m string
		if mRaw, ok := full["matcher"]; ok {
			_ = json.Unmarshal(mRaw, &m)
		}
		if m != matcher {
			updated = append(updated, entryRaw)
			continue
		}

		var hooks []json.RawMessage
		if hRaw, ok := full["hooks"]; ok {
			_ = json.Unmarshal(hRaw, &hooks)
		}

		changed := false
		var newHooks []json.RawMessage
		for _, hookRaw := range hooks {
			var h struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			}
			_ = json.Unmarshal(hookRaw, &h)
			if h.Command == cmd && h.Timeout != newTimeout {
				h.Timeout = newTimeout
				replaced, err := marshalNoEscape(h)
				if err != nil {
					return err
				}
				newHooks = append(newHooks, replaced)
				changed = true
			} else {
				newHooks = append(newHooks, hookRaw)
			}
		}

		if !changed {
			updated = append(updated, entryRaw)
			continue
		}

		full["hooks"], err = marshalNoEscape(newHooks)
		if err != nil {
			return err
		}
		rebuilt, err := marshalNoEscape(full)
		if err != nil {
			return err
		}
		updated = append(updated, rebuilt)
	}

	return writeJSONFn(settingsPath, []string{"hooks", "PreToolUse"}, updated)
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
