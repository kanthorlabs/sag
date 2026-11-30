package depstore

import (
	"testing"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func fromDoc(expiresAt string) awssso.SSOSecret {
	return awssso.SSOSecret{
		AccessToken: "from-at-abc",
		ExpiresAt:   expiresAt,
		AccountId:   "123456789012",
		RoleName:    "ReadOnly",
		Region:      "us-east-1",
		StartUrl:    "https://example.awsapps.com/start",
	}
}

func storedDoc(expiresAt string) awssso.SSOSecret {
	s := fromDoc(expiresAt)
	s.AccessToken = "stored-at-abc"
	return s
}

func TestSelectUsesLaterStoredDocument(t *testing.T) {
	from := fromDoc("2026-12-01T00:00:00Z")
	stored := storedDoc("2026-12-02T00:00:00Z")

	got := Select(from, stored, true)
	if got.AccessToken != stored.AccessToken {
		t.Fatalf("want stored doc, got AccessToken=%q", got.AccessToken)
	}
}

func TestSelectUsesFromWhenStoredIsEarlier(t *testing.T) {
	from := fromDoc("2026-12-02T00:00:00Z")
	stored := storedDoc("2026-12-01T00:00:00Z")

	got := Select(from, stored, true)
	if got.AccessToken != from.AccessToken {
		t.Fatalf("want from doc, got AccessToken=%q", got.AccessToken)
	}
}

func TestSelectUsesFromForDifferentIdentity(t *testing.T) {
	from := fromDoc("2026-12-01T00:00:00Z")
	stored := storedDoc("2026-12-02T00:00:00Z")
	stored.AccountId = "999999999999"

	got := Select(from, stored, true)
	if got.AccessToken != from.AccessToken {
		t.Fatalf("want from doc for different identity, got AccessToken=%q", got.AccessToken)
	}
}

func TestSelectUsesFromWhenStoredNotFound(t *testing.T) {
	from := fromDoc("2026-12-01T00:00:00Z")
	stored := storedDoc("2026-12-02T00:00:00Z")

	got := Select(from, stored, false)
	if got.AccessToken != from.AccessToken {
		t.Fatalf("want from doc when stored not found, got AccessToken=%q", got.AccessToken)
	}
}

func TestSelectUsesFromWhenStoredExpiryUnparsable(t *testing.T) {
	from := fromDoc("2026-12-01T00:00:00Z")
	stored := storedDoc("not-a-date")

	got := Select(from, stored, true)
	if got.AccessToken != from.AccessToken {
		t.Fatalf("want from doc when stored ExpiresAt unparsable, got AccessToken=%q", got.AccessToken)
	}
}

func TestSelectUsesStoredWhenFromExpiryUnparsable(t *testing.T) {
	from := fromDoc("not-a-date")
	stored := storedDoc("2026-12-01T00:00:00Z")

	got := Select(from, stored, true)
	if got.AccessToken != stored.AccessToken {
		t.Fatalf("want stored doc when from ExpiresAt unparsable, got AccessToken=%q", got.AccessToken)
	}
}

func TestSelectUsesStoredWhenFromExpiryEmpty(t *testing.T) {
	from := fromDoc("")
	stored := storedDoc("2026-12-01T00:00:00Z")

	got := Select(from, stored, true)
	if got.AccessToken != stored.AccessToken {
		t.Fatalf("want stored doc when from ExpiresAt empty, got AccessToken=%q", got.AccessToken)
	}
}

func TestSelectUsesFromWhenExpiryEqual(t *testing.T) {
	from := fromDoc("2026-12-01T00:00:00Z")
	stored := storedDoc("2026-12-01T00:00:00Z")

	got := Select(from, stored, true)
	if got.AccessToken != from.AccessToken {
		t.Fatalf("want from doc when expiry equal, got AccessToken=%q", got.AccessToken)
	}
}
