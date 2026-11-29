package cloud

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type awsProvider struct{}

var AWS Provider = awsProvider{}

func (awsProvider) Name() string { return "aws" }

func (awsProvider) Supported() bool { return true }

func (awsProvider) InPATH(pathEnv string) bool {
	return inPATH("aws", pathEnv)
}

func (awsProvider) SSOProfiles(configPath string) ([]string, error) {
	return awssso.ListSSOProfiles(configPath)
}

type unsupportedProvider struct{ name string }

var Az Provider = unsupportedProvider{"az"}
var GCloud Provider = unsupportedProvider{"gcloud"}

func (p unsupportedProvider) Name() string { return p.name }

func (p unsupportedProvider) Supported() bool { return false }

func (p unsupportedProvider) InPATH(pathEnv string) bool {
	return inPATH(p.name, pathEnv)
}

func (p unsupportedProvider) SSOProfiles(_ string) ([]string, error) { return nil, nil }

func inPATH(name, pathEnv string) bool {
	if pathEnv == "" {
		pathEnv = os.Getenv("PATH")
	}
	for _, dir := range strings.Split(pathEnv, ":") {
		if dir == "" {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, name))
		if err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func All() []Provider {
	return []Provider{AWS, Az, GCloud}
}
