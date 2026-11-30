package credential

import (
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func usableTestToken(accessExpiry, regExpiry time.Time) awssso.SSOSecret {
	return awssso.SSOSecret{
		AccessToken:           "fake-access",
		ExpiresAt:             accessExpiry.UTC().Format(time.RFC3339),
		RefreshToken:          "fake-refresh",
		ClientId:              "fake-client",
		ClientSecret:          "fake-client-key",
		RegistrationExpiresAt: regExpiry.UTC().Format(time.RFC3339),
	}
}

func TestSSOTokenUsable(t *testing.T) {
	now := time.Now()
	day := 24 * time.Hour
	cases := []struct {
		name string
		tok  func() awssso.SSOSecret
		want bool
	}{
		{"fresh login token valid for 59 minutes", func() awssso.SSOSecret {
			tok := usableTestToken(now.Add(59*time.Minute), now.Add(day))
			tok.RefreshToken = ""
			return tok
		}, true},
		{"expired access token with refresh token and live registration", func() awssso.SSOSecret {
			return usableTestToken(now.Add(-time.Hour), now.Add(day))
		}, true},
		{"expired access token without refresh token", func() awssso.SSOSecret {
			tok := usableTestToken(now.Add(-time.Hour), now.Add(day))
			tok.RefreshToken = ""
			return tok
		}, false},
		{"expired access token with expired registration", func() awssso.SSOSecret {
			return usableTestToken(now.Add(-time.Hour), now.Add(-time.Minute))
		}, false},
		{"expired access token without client key", func() awssso.SSOSecret {
			tok := usableTestToken(now.Add(-time.Hour), now.Add(day))
			tok.ClientSecret = ""
			return tok
		}, false},
		{"expired access token without client id", func() awssso.SSOSecret {
			tok := usableTestToken(now.Add(-time.Hour), now.Add(day))
			tok.ClientId = ""
			return tok
		}, false},
		{"expired access token with unreadable registration expiry", func() awssso.SSOSecret {
			tok := usableTestToken(now.Add(-time.Hour), now.Add(day))
			tok.RegistrationExpiresAt = "soon"
			return tok
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ssoTokenUsable(c.tok(), now); got != c.want {
				t.Fatalf("ssoTokenUsable = %v; want %v", got, c.want)
			}
		})
	}
}
