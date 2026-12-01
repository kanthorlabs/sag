package daemon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func ssoCredential(t *testing.T, s awssso.SSOSecret) secret.Credential {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return secret.NewCredential("test", b)
}

func TestSelectStorageIdentitySecret_NoPeerMatch(t *testing.T) {
	candidate := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		ExpiresAt: time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
	}
	other := awssso.SSOSecret{
		AccountId: "222222222222",
		RoleName:  "RoleB",
		ExpiresAt: time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339),
	}
	creds := map[string]secret.Credential{
		instance.Default().DepSecret("depA"): ssoCredential(t, other),
	}
	got := selectStorageIdentitySecret(nil, creds, candidate, instance.Default())
	if got.AccountId != candidate.AccountId || got.RoleName != candidate.RoleName || got.ExpiresAt != candidate.ExpiresAt {
		t.Fatalf("expected candidate returned unchanged, got %+v", got)
	}
}

func TestSelectStorageIdentitySecret_PeerNewerExpiresAt(t *testing.T) {
	candidate := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: time.Now().Add(1 * time.Hour).UTC().Format(time.RFC3339),
	}
	newer := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339),
	}
	creds := map[string]secret.Credential{
		instance.Default().DepSecret("depA"): ssoCredential(t, newer),
	}
	got := selectStorageIdentitySecret(nil, creds, candidate, instance.Default())
	if got.ExpiresAt != newer.ExpiresAt {
		t.Fatalf("expected dep secret with newer ExpiresAt, got %s", got.ExpiresAt)
	}
}

func TestSelectStorageIdentitySecret_PeerOlderExpiresAt(t *testing.T) {
	candidate := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339),
	}
	older := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		Region:    "us-east-1",
		StartUrl:  "https://example.awsapps.com/start",
		ExpiresAt: time.Now().Add(1 * time.Hour).UTC().Format(time.RFC3339),
	}
	creds := map[string]secret.Credential{
		instance.Default().DepSecret("depA"): ssoCredential(t, older),
	}
	got := selectStorageIdentitySecret(nil, creds, candidate, instance.Default())
	if got.ExpiresAt != candidate.ExpiresAt {
		t.Fatalf("expected candidate returned (newer ExpiresAt), got %s", got.ExpiresAt)
	}
}

func TestErrStorageSSOExpired(t *testing.T) {
	if ErrStorageSSOExpired == nil {
		t.Fatal("ErrStorageSSOExpired must not be nil")
	}
	want := "aws sso session expired; run sag storage login"
	if ErrStorageSSOExpired.Error() != want {
		t.Fatalf("expected %q, got %q", want, ErrStorageSSOExpired.Error())
	}
}

func TestSelectStorageIdentitySecret_PeerOfOwnInstanceOnly(t *testing.T) {
	candidate := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		ExpiresAt: time.Now().Add(1 * time.Hour).UTC().Format(time.RFC3339),
	}
	ownPeer := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		ExpiresAt: time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339),
	}
	foreignPeer := awssso.SSOSecret{
		AccountId: "111111111111",
		RoleName:  "RoleA",
		ExpiresAt: time.Now().Add(5 * time.Hour).UTC().Format(time.RFC3339),
	}
	e2e := instance.Default()
	e2e.Name = "sag-e2e"
	creds := map[string]secret.Credential{
		e2e.DepSecret("depA"):                ssoCredential(t, ownPeer),
		instance.Default().DepSecret("depB"): ssoCredential(t, foreignPeer),
	}
	got := selectStorageIdentitySecret(nil, creds, candidate, e2e)
	if got.ExpiresAt != ownPeer.ExpiresAt {
		t.Fatalf("ExpiresAt = %s; want the peer of instance sag-e2e (%s)", got.ExpiresAt, ownPeer.ExpiresAt)
	}
}

func TestBuildStorageProviderReadsInstanceSecret(t *testing.T) {
	e2e := instance.Default()
	e2e.Name = "sag-e2e"
	sso := awssso.SSOSecret{AccountId: "111111111111", RoleName: "RoleA", Region: "us-east-1"}

	liveOnly := map[string]secret.Credential{"sag-storage-aws.sso": ssoCredential(t, sso)}
	if _, err := buildStorageProvider(liveOnly, nil, scrub.New(nil), e2e); err == nil {
		t.Fatal("instance sag-e2e built a provider from sag-storage-aws.sso; want errStorageSSOMissing")
	}

	own := map[string]secret.Credential{"sag-e2e-storage-aws.sso": ssoCredential(t, sso)}
	if _, err := buildStorageProvider(own, nil, scrub.New(nil), e2e); err != nil {
		t.Fatalf("instance sag-e2e with sag-e2e-storage-aws.sso: %v", err)
	}
}
