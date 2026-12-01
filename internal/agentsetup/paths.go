package agentsetup

import (
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/instance"
)

func AgentSetupKey(harness Harness, cfgDir string) string {
	return string(harness) + ":" + cfgDir
}

func HarnessConfigDir(harness Harness, env map[string]string, home string) string {
	var dir string
	switch harness {
	case HarnessPi:
		dir = PiPaths(env["PI_CODING_AGENT_DIR"], home, instance.Default()).Dir
	default:
		dir = ClaudeCodePaths(env["CLAUDE_CONFIG_DIR"], home, instance.Default()).Dir
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

type HarnessPaths struct {
	Dir          string
	MCPFile      string
	SkillFile    string
	SettingsFile string
	GuardFile    string
}

func ClaudeCodePaths(claudeConfigDir, home string, inst instance.Names) HarnessPaths {
	dir := filepath.Join(home, ".claude")
	mcpFile := filepath.Join(home, ".claude.json")
	if claudeConfigDir != "" {
		dir = claudeConfigDir
		mcpFile = filepath.Join(claudeConfigDir, ".claude.json")
	}
	return HarnessPaths{
		Dir:          dir,
		MCPFile:      mcpFile,
		SkillFile:    inst.SkillFile(dir),
		SettingsFile: filepath.Join(dir, "settings.json"),
	}
}

func PiPaths(piAgentDir, home string, inst instance.Names) HarnessPaths {
	dir := filepath.Join(home, ".pi", "agent")
	if piAgentDir != "" {
		dir = piAgentDir
	}
	return HarnessPaths{
		Dir:       dir,
		MCPFile:   filepath.Join(dir, "mcp.json"),
		SkillFile: inst.SkillFile(dir),
		GuardFile: filepath.Join(dir, "extensions", "sag-guard.ts"),
	}
}

func ShellProfile(goos, shell, zdotdir, home string) (string, bool) {
	base := filepath.Base(shell)
	switch base {
	case "zsh":
		dir := home
		if zdotdir != "" {
			dir = zdotdir
		}
		return filepath.Join(dir, ".zshrc"), true
	case "bash":
		if goos == "darwin" {
			return filepath.Join(home, ".bash_profile"), true
		}
		return filepath.Join(home, ".bashrc"), true
	default:
		return "", false
	}
}
