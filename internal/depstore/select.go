package depstore

import (
	"time"

	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func sameIdentity(a, b awssso.SSOSecret) bool {
	return a.AccountId == b.AccountId &&
		a.RoleName == b.RoleName &&
		a.Region == b.Region &&
		a.StartUrl == b.StartUrl
}

func Select(fromSecret awssso.SSOSecret, stored awssso.SSOSecret, storedFound bool) awssso.SSOSecret {
	if !storedFound {
		return fromSecret
	}
	if !sameIdentity(fromSecret, stored) {
		return fromSecret
	}
	storedExp, storedErr := time.Parse(time.RFC3339, stored.ExpiresAt)
	secretExp, secretErr := time.Parse(time.RFC3339, fromSecret.ExpiresAt)
	if storedErr != nil {
		return fromSecret
	}
	if secretErr != nil {
		return stored
	}
	if storedExp.After(secretExp) {
		return stored
	}
	return fromSecret
}

func SelectNewest(base awssso.SSOSecret, candidates []awssso.SSOSecret) awssso.SSOSecret {
	best := base
	bestExp, bestErr := time.Parse(time.RFC3339, base.ExpiresAt)
	for _, c := range candidates {
		if !sameIdentity(base, c) {
			continue
		}
		cExp, cErr := time.Parse(time.RFC3339, c.ExpiresAt)
		if cErr != nil {
			continue
		}
		if bestErr != nil || cExp.After(bestExp) {
			best = c
			bestExp = cExp
			bestErr = nil
		}
	}
	return best
}
