package credential

import (
	"time"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func ssoTokenUsable(tok awssso.SSOSecret, now time.Time) bool {
	if !awssso.TokenExpired(tok.ExpiresAt) {
		return true
	}
	if tok.RefreshToken == "" || tok.ClientId == "" || tok.ClientSecret == "" {
		return false
	}
	reg, err := time.Parse(time.RFC3339, tok.RegistrationExpiresAt)
	if err != nil {
		return false
	}
	return now.Before(reg)
}
