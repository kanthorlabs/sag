//go:build !devxe2e

package dxh

import "context"

func removeLocalStackGroupSecrets(_ context.Context) error { return nil }
