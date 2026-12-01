package daemon

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/depstore"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

var (
	errDependencySecretNotLoaded = errors.New("dependency sso secret not loaded")
	errDependencySecretParse     = errors.New("dependency sso secret parse failed")
)

func DependencySecretName(name string) string {
	return "sag-dep-" + name + ".sso"
}

func DependencyOpenConfig(name string, d config.Dependency, creds map[string]secret.Credential, store *depstore.Store, scrubber scrub.Scrubber, log *slog.Logger) (core.DependencyConfig, error) {
	dcfg := core.DependencyConfig{
		"name":     name,
		"target":   d.Target,
		"region":   d.Region,
		"profile":  d.Profile,
		"document": d.Document,
	}
	if d.Kind != "aws-ssm" {
		return dcfg, nil
	}
	cred, ok := creds[DependencySecretName(name)]
	if !ok {
		return nil, errDependencySecretNotLoaded
	}
	var ssoSec awssso.SSOSecret
	if err := json.Unmarshal(cred.Reveal(), &ssoSec); err != nil {
		return nil, errDependencySecretParse
	}
	if store != nil {
		ssoSec = selectDependencySecret(log, store, name, ssoSec)
	}
	ssoSec = selectSharedIdentitySecret(log, store, name, creds, ssoSec)
	if ssoSec.AccessToken != "" {
		scrubber.Add(secret.NewCredential(name+"-sso-access", []byte(ssoSec.AccessToken)))
	}
	if ssoSec.RefreshToken != "" {
		scrubber.Add(secret.NewCredential(name+"-sso-refresh", []byte(ssoSec.RefreshToken)))
	}
	if ssoSec.ClientSecret != "" {
		scrubber.Add(secret.NewCredential(name+"-sso-client-secret", []byte(ssoSec.ClientSecret)))
	}
	dcfg["ssoSecret"] = ssoSec
	dcfg["scrubFn"] = func(v string) {
		scrubber.Add(secret.NewCredential(name+"-tok", []byte(v)))
	}
	return dcfg, nil
}

func selectDependencySecret(log *slog.Logger, store *depstore.Store, name string, fromSecret awssso.SSOSecret) awssso.SSOSecret {
	stored, found, err := store.Read(name)
	if err != nil {
		log.Warn("dependency store ignored", "dep_name", name, "error", err.Error())
		return fromSecret
	}
	return depstore.Select(fromSecret, stored, found)
}

func selectSharedIdentitySecret(log *slog.Logger, store *depstore.Store, name string, creds map[string]secret.Credential, candidate awssso.SSOSecret) awssso.SSOSecret {
	const prefix = "sag-dep-"
	const suffix = ".sso"
	var peers []awssso.SSOSecret
	for key, cred := range creds {
		if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, suffix) {
			continue
		}
		peerName := key[len(prefix) : len(key)-len(suffix)]
		if peerName == name {
			continue
		}
		var sec awssso.SSOSecret
		if err := json.Unmarshal(cred.Reveal(), &sec); err != nil {
			continue
		}
		peers = append(peers, sec)
		if store != nil {
			stored, found, err := store.Read(peerName)
			if err != nil {
				log.Warn("dependency store ignored", "dep_name", peerName, "error", err.Error())
			} else if found {
				peers = append(peers, stored)
			}
		}
	}
	if len(peers) == 0 {
		return candidate
	}
	return depstore.SelectNewest(candidate, peers)
}
