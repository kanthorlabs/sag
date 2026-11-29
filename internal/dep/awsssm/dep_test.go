package awsssm

import (
	"context"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

func TestDPAC21_SSOExpiredText(t *testing.T) {
	cfg := core.DependencyConfig{
		"name":    "bastion",
		"target":  "i-0abc123",
		"region":  "us-east-1",
		"ssoSecret": awssso.SSOSecret{
			ExpiresAt: "2020-01-01T00:00:00Z",
		},
	}
	d, err := newDep(cfg)
	if err != nil {
		t.Fatalf("newDep: %v", err)
	}
	err = d.Start(context.Background())
	if err == nil {
		t.Fatal("Start must return error when SSO is expired")
	}
	want := "aws sso session expired; run sag credential refresh bastion"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("Start error = %q; want it to contain %q", err.Error(), want)
	}
}
