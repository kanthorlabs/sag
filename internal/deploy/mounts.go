package deploy

import (
	"maps"
	"slices"
	"strings"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/storagesecret"
)

func SecretMounts(cfg *config.Config) []string {
	inst := resolveInstance(cfg)
	masterKey := inst.MasterKeySecret()
	secretNames := map[string]struct{}{}
	for _, ref := range []config.SecretRef{cfg.Server.TLSCert, cfg.Server.TLSKey} {
		if ref != "" && !isAWSRef(ref) {
			secretNames[string(ref)] = struct{}{}
		}
	}
	if cfg.Storage.AWS.Credentials != "" {
		secretNames[string(cfg.Storage.AWS.Credentials)] = struct{}{}
	}
	for _, r := range cfg.Resources {
		if r.Connection != "" && !isAWSRef(r.Connection) {
			secretNames[groupItemOrRef(r.Connection)] = struct{}{}
		}
		if r.TLSCA != "" && !isAWSRef(r.TLSCA) {
			secretNames[string(r.TLSCA)] = struct{}{}
		}
	}
	delete(secretNames, masterKey)
	rest := slices.Sorted(maps.Keys(secretNames))
	return append([]string{masterKey}, rest...)
}

func DepSecretNames(cfg *config.Config) []string {
	inst := resolveInstance(cfg)
	var names []string
	for depName, d := range cfg.Dependencies {
		if d.Kind == "aws-ssm" {
			names = append(names, inst.DepSecret(depName))
		}
	}
	if cfg.Storage.AWS.Profile != "" {
		names = append(names, storagesecret.SecretName)
	}
	slices.Sort(names)
	return names
}

func isAWSRef(ref config.SecretRef) bool {
	return strings.HasPrefix(string(ref), "aws-sm:")
}

func groupItemOrRef(ref config.SecretRef) string {
	s := string(ref)
	if item, _, ok := strings.Cut(s, "#"); ok {
		return item
	}
	return s
}
