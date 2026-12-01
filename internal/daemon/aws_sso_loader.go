package daemon

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/kanthorlabs/sag/internal/depstore"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssm"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
	"github.com/kanthorlabs/sag/internal/storagesecret"
)

var errStorageSSOMissing = errors.New("storage sso secret not loaded")
var errStorageSSOMalformed = errors.New("storage sso secret parse failed")

var ErrStorageSSOExpired = errors.New("aws sso session expired; run sag storage login")

func newAWSDaemonSSO(region string, provider *awssso.Provider) (AWSLoader, error) {
	return NewSSOBackend(region, provider), nil
}

func NewSSOBackend(region string, provider *awssso.Provider) *awssm.Backend {
	creds := aws.CredentialsProviderFunc(func(ctx context.Context) (aws.Credentials, error) {
		key, sec, tok, err := provider.GetRoleCredentials(ctx)
		if err != nil {
			if errors.Is(err, awssso.ErrSSOExpired) {
				return aws.Credentials{}, ErrStorageSSOExpired
			}
			return aws.Credentials{}, err
		}
		return aws.Credentials{
			AccessKeyID:     key,
			SecretAccessKey: sec,
			SessionToken:    tok,
		}, nil
	})
	return awssm.NewDaemonSSO(region, creds)
}

func buildStorageProvider(creds map[string]secret.Credential, store *depstore.Store, scrubber scrub.Scrubber, names instance.Names) (*awssso.Provider, error) {
	cred, ok := creds[storagesecret.SecretName]
	if !ok {
		return nil, errStorageSSOMissing
	}
	var ssoSec awssso.SSOSecret
	if err := json.Unmarshal(cred.Reveal(), &ssoSec); err != nil {
		return nil, errStorageSSOMalformed
	}
	ssoSec = selectStorageIdentitySecret(store, creds, ssoSec, names)
	provider := awssso.NewProvider(ssoSec, func(v string) {
		scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-tok", []byte(v)))
	}, awssso.SSOEndpointOptions{})
	if ssoSec.AccessToken != "" {
		scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-access", []byte(ssoSec.AccessToken)))
	}
	if ssoSec.RefreshToken != "" {
		scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-refresh", []byte(ssoSec.RefreshToken)))
	}
	if ssoSec.ClientSecret != "" {
		scrubber.Add(secret.NewCredential(storagesecret.SecretName+"-client-secret", []byte(ssoSec.ClientSecret)))
	}
	return provider, nil
}

func selectStorageIdentitySecret(store *depstore.Store, creds map[string]secret.Credential, candidate awssso.SSOSecret, names instance.Names) awssso.SSOSecret {
	var peers []awssso.SSOSecret
	for key, cred := range creds {
		peerName, ok := names.ParseDepSecret(key)
		if !ok {
			continue
		}
		var sec awssso.SSOSecret
		if err := json.Unmarshal(cred.Reveal(), &sec); err != nil {
			continue
		}
		if sec.AccountId != candidate.AccountId || sec.RoleName != candidate.RoleName {
			continue
		}
		peers = append(peers, sec)
		if store != nil {
			stored, found, err := store.Read(peerName)
			if err == nil && found {
				peers = append(peers, stored)
			}
		}
	}
	if len(peers) == 0 {
		return candidate
	}
	return depstore.SelectNewest(candidate, peers)
}
