package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/depstore"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func fakeSSOSecret(access string, expires time.Time) awssso.SSOSecret {
	return awssso.SSOSecret{
		AccessToken: access,
		ExpiresAt:   expires.UTC().Format(time.RFC3339),
		Region:      "eu-west-1",
		StartUrl:    "https://example.invalid/start",
		AccountId:   "000000000000",
		RoleName:    "reader",
	}
}

func ssoCreds(t *testing.T, name string, sec awssso.SSOSecret) map[string]secret.Credential {
	t.Helper()
	raw, err := json.Marshal(sec)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]secret.Credential{DependencySecretName(instance.Default(), name): secret.NewCredential(DependencySecretName(instance.Default(), name), raw)}
}

func TestDependencyOpenConfigReadsSSOSecret(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	sec := fakeSSOSecret("fake-access-from-secret", time.Now().Add(time.Hour))
	scrubber := scrub.New(nil)
	d := config.Dependency{Kind: "aws-ssm", Target: "i-test", Region: "eu-west-1"}

	dcfg, err := DependencyOpenConfig("bastion", d, ssoCreds(t, "bastion", sec), nil, scrubber, log, instance.Default())
	if err != nil {
		t.Fatalf("DependencyOpenConfig: %v", err)
	}
	got, ok := dcfg["ssoSecret"].(awssso.SSOSecret)
	if !ok || got.AccessToken != sec.AccessToken {
		t.Fatal("ssoSecret is not the secret from the credentials")
	}
	if dcfg["name"] != "bastion" || dcfg["target"] != "i-test" {
		t.Fatalf("name or target not set: %v %v", dcfg["name"], dcfg["target"])
	}
	if out := scrubber.String("token fake-access-from-secret"); strings.Contains(out, "fake-access-from-secret") {
		t.Fatal("scrubber does not redact the access token")
	}
}

func TestDependencyOpenConfigPrefersNewerStoredToken(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	store := depstore.New(t.TempDir(), bytes.Repeat([]byte{9}, 32))
	stored := fakeSSOSecret("fake-access-from-store", time.Now().Add(2*time.Hour))
	if err := store.Write("bastion", stored); err != nil {
		t.Fatalf("store.Write: %v", err)
	}
	sec := fakeSSOSecret("fake-access-from-secret", time.Now().Add(-time.Hour))
	d := config.Dependency{Kind: "aws-ssm"}

	dcfg, err := DependencyOpenConfig("bastion", d, ssoCreds(t, "bastion", sec), store, scrub.New(nil), log, instance.Default())
	if err != nil {
		t.Fatalf("DependencyOpenConfig: %v", err)
	}
	if got := dcfg["ssoSecret"].(awssso.SSOSecret); got.AccessToken != stored.AccessToken {
		t.Fatal("ssoSecret is not the newer token from the store")
	}
}

func TestDependencyOpenConfigMissingSecret(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	d := config.Dependency{Kind: "aws-ssm"}
	_, err := DependencyOpenConfig("bastion", d, map[string]secret.Credential{}, nil, scrub.New(nil), log, instance.Default())
	if !errors.Is(err, errDependencySecretNotLoaded) {
		t.Fatalf("err = %v; want errDependencySecretNotLoaded", err)
	}
}

func ssoCredsMulti(t *testing.T, entries map[string]awssso.SSOSecret) map[string]secret.Credential {
	t.Helper()
	creds := make(map[string]secret.Credential, len(entries))
	for name, sec := range entries {
		raw, err := json.Marshal(sec)
		if err != nil {
			t.Fatal(err)
		}
		key := DependencySecretName(instance.Default(), name)
		creds[key] = secret.NewCredential(key, raw)
	}
	return creds
}

func fakeSSOSecretWithAccount(access string, expires time.Time, accountID string) awssso.SSOSecret {
	s := fakeSSOSecret(access, expires)
	s.AccountId = accountID
	return s
}

func TestDependencyOpenConfigPrefersNewerPeerSecret(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	d := config.Dependency{Kind: "aws-ssm"}

	alphaOld := fakeSSOSecret("alpha-old-token", time.Now().Add(-time.Hour))
	betaNewer := fakeSSOSecret("beta-newer-token", time.Now().Add(2*time.Hour))

	creds := ssoCredsMulti(t, map[string]awssso.SSOSecret{
		"alpha": alphaOld,
		"beta":  betaNewer,
	})

	dcfg, err := DependencyOpenConfig("alpha", d, creds, nil, scrub.New(nil), log, instance.Default())
	if err != nil {
		t.Fatalf("DependencyOpenConfig: %v", err)
	}
	got := dcfg["ssoSecret"].(awssso.SSOSecret)
	if got.AccessToken != betaNewer.AccessToken {
		t.Fatalf("expected peer token %q; got %q", betaNewer.AccessToken, got.AccessToken)
	}
}

func TestDependencyOpenConfigDoesNotCrossIdentity(t *testing.T) {
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	d := config.Dependency{Kind: "aws-ssm"}

	alphaToken := fakeSSOSecret("alpha-token", time.Now().Add(time.Hour))
	otherAccount := fakeSSOSecretWithAccount("other-account-token", time.Now().Add(3*time.Hour), "999999999999")

	creds := ssoCredsMulti(t, map[string]awssso.SSOSecret{
		"alpha": alphaToken,
		"beta":  otherAccount,
	})

	dcfg, err := DependencyOpenConfig("alpha", d, creds, nil, scrub.New(nil), log, instance.Default())
	if err != nil {
		t.Fatalf("DependencyOpenConfig: %v", err)
	}
	got := dcfg["ssoSecret"].(awssso.SSOSecret)
	if got.AccessToken != alphaToken.AccessToken {
		t.Fatalf("expected own token %q; got token from different identity %q", alphaToken.AccessToken, got.AccessToken)
	}
}
