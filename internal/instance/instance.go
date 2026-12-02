package instance

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
)

const (
	DefaultName = "sag"
	DefaultPort = 8443
)

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

type Names struct {
	Name  string
	Port  int
	Image string
}

func Default() Names {
	return Names{Name: DefaultName, Port: DefaultPort}
}

func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("instance name %q must match %s", name, namePattern.String())
	}
	return nil
}

func (n Names) Container() string {
	return n.Name
}

func (n Names) Volume() string {
	return n.Name + "-state"
}

func (n Names) MasterKeySecret() string {
	return n.Name + "-master-key"
}

func (n Names) TLSCertSecret() string {
	return n.Name + "-tls-cert"
}

func (n Names) TLSKeySecret() string {
	return n.Name + "-tls-key"
}

func (n Names) ResConnSecret(resource string) string {
	return n.Name + "-res-" + resource + ".conn"
}

func (n Names) ResCASecret(resource string) string {
	return n.Name + "-res-" + resource + ".ca"
}

func (n Names) StorageSSOSecret() string {
	return n.Name + "-storage-aws.sso"
}

func (n Names) DepSecret(dep string) string {
	return n.Name + "-dep-" + dep + ".sso"
}

func (n Names) ParseResConnSecret(secretName string) (resource string, ok bool) {
	prefix := n.Name + "-res-"
	const suffix = ".conn"
	if len(secretName) <= len(prefix)+len(suffix) {
		return "", false
	}
	if secretName[:len(prefix)] != prefix {
		return "", false
	}
	if secretName[len(secretName)-len(suffix):] != suffix {
		return "", false
	}
	return secretName[len(prefix) : len(secretName)-len(suffix)], true
}

func (n Names) LaunchAgent() string {
	return "net.kanthorlabs." + n.Name
}

func (n Names) Quadlet() string {
	return n.Name + ".container"
}

func (n Names) SystemdUnit() string {
	return n.Name
}

func (n Names) LogSubdir() string {
	return n.Name
}

func (n Names) MCPServerKey() string {
	return n.Name
}

func (n Names) AllowPattern() string {
	return "mcp__" + n.Name + "__.*"
}

func (n Names) SkillFile(dir string) string {
	return filepath.Join(dir, "skills", n.Name, "SKILL.md")
}

func (n Names) PortStr() string {
	return strconv.Itoa(n.Port)
}

func (n Names) TCPForward() string {
	return "127.0.0.1:" + strconv.Itoa(n.Port)
}

func (n Names) HealthzURL() string {
	return "https://localhost:" + strconv.Itoa(n.Port) + "/healthz"
}

func (n Names) MCPURL() string {
	return "https://localhost:" + strconv.Itoa(n.Port) + "/mcp"
}

func (n Names) IsDefault() bool {
	return n.Name == DefaultName
}

func (n Names) Label() string {
	return "sag.instance=" + n.Name
}

func (n Names) AwsCredentialsSecret() string {
	return n.Name + "-aws-credentials"
}

func (n Names) PiLoginHookFile() string {
	return n.Name + "-login.ts"
}

func (n Names) ParseDepSecret(secretName string) (dep string, ok bool) {
	prefix := n.Name + "-dep-"
	const suffix = ".sso"
	if len(secretName) <= len(prefix)+len(suffix) {
		return "", false
	}
	if secretName[:len(prefix)] != prefix {
		return "", false
	}
	if secretName[len(secretName)-len(suffix):] != suffix {
		return "", false
	}
	return secretName[len(prefix) : len(secretName)-len(suffix)], true
}
