package depstore

import (
	"testing"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func baseSecret(expiresAt string) awssso.SSOSecret {
	return awssso.SSOSecret{
		AccessToken: "secret-token",
		ExpiresAt:   expiresAt,
		AccountId:   "123456789012",
		RoleName:    "ReadOnly",
		Region:      "us-east-1",
		StartUrl:    "https://example.awsapps.com/start",
	}
}

func storedSecret(expiresAt string) awssso.SSOSecret {
	s := baseSecret(expiresAt)
	s.AccessToken = "stored-token"
	return s
}

func TestLC_AC4a_StoredLaterUsed(t *testing.T) {
	secret := baseSecret("2026-12-01T00:00:00Z")
	stored := storedSecret("2026-12-02T00:00:00Z")

	got := Select(secret, stored, true)
	if got.AccessToken != stored.AccessToken {
		t.Fatalf("want stored token, got %q", got.AccessToken)
	}
}

func TestLC_AC4b_StoredEarlierNotUsed(t *testing.T) {
	secret := baseSecret("2026-12-02T00:00:00Z")
	stored := storedSecret("2026-12-01T00:00:00Z")

	got := Select(secret, stored, true)
	if got.AccessToken != secret.AccessToken {
		t.Fatalf("want secret token, got %q", got.AccessToken)
	}
}

func TestLC_AC4c_DifferentIdentityNotUsed(t *testing.T) {
	secret := baseSecret("2026-12-01T00:00:00Z")
	stored := storedSecret("2026-12-02T00:00:00Z")
	stored.AccountId = "999999999999"

	got := Select(secret, stored, true)
	if got.AccessToken != secret.AccessToken {
		t.Fatalf("want secret token for different identity, got %q", got.AccessToken)
	}
}

func TestSelectStoredNotFound(t *testing.T) {
	secret := baseSecret("2026-12-01T00:00:00Z")
	stored := storedSecret("2026-12-02T00:00:00Z")

	got := Select(secret, stored, false)
	if got.AccessToken != secret.AccessToken {
		t.Fatalf("want secret token when stored not found, got %q", got.AccessToken)
	}
}

func TestSelectUnparsableStoredExpiry(t *testing.T) {
	secret := baseSecret("2026-12-01T00:00:00Z")
	stored := storedSecret("not-a-date")

	got := Select(secret, stored, true)
	if got.AccessToken != secret.AccessToken {
		t.Fatalf("want secret token when stored ExpiresAt unparsable, got %q", got.AccessToken)
	}
}

func TestSelectUnparsableSecretExpiry(t *testing.T) {
	secret := baseSecret("not-a-date")
	stored := storedSecret("2026-12-01T00:00:00Z")

	got := Select(secret, stored, true)
	if got.AccessToken != stored.AccessToken {
		t.Fatalf("want stored token when secret ExpiresAt unparsable, got %q", got.AccessToken)
	}
}

func TestSelectEmptySecretExpiry(t *testing.T) {
	secret := baseSecret("")
	stored := storedSecret("2026-12-01T00:00:00Z")

	got := Select(secret, stored, true)
	if got.AccessToken != stored.AccessToken {
		t.Fatalf("want stored token when secret ExpiresAt empty, got %q", got.AccessToken)
	}
}

func TestSelectEqualExpiry(t *testing.T) {
	secret := baseSecret("2026-12-01T00:00:00Z")
	stored := storedSecret("2026-12-01T00:00:00Z")

	got := Select(secret, stored, true)
	if got.AccessToken != secret.AccessToken {
		t.Fatalf("want secret token when expiry equal, got %q", got.AccessToken)
	}
}
