package deploy_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/deploy"
)

func depCfg() *config.Config {
	return &config.Config{
		Server: config.Server{
			TLSCert: config.SecretRef("sag-tls-cert"),
			TLSKey:  config.SecretRef("sag-tls-key"),
		},
		Dependencies: map[string]config.Dependency{
			"bastion": {Kind: "aws-ssm"},
		},
	}
}

func TestDepSecretNamesForAWSSSM(t *testing.T) {
	names := deploy.DepSecretNames(depCfg())
	if !slices.Contains(names, "sag-dep-bastion.sso") {
		t.Fatalf("DepSecretNames missing sag-dep-bastion.sso: %v", names)
	}
}

func TestDepSecretInRunArgs(t *testing.T) {
	args := deploy.RunArgs(depCfg(), deploy.RunOpts{Image: "img", ConfigSource: "c"})
	const want = "sag-dep-bastion.sso,type=mount,uid=65532,mode=0400"
	for i, a := range args {
		if a == "--secret" && i+1 < len(args) && args[i+1] == want {
			return
		}
	}
	t.Fatalf("RunArgs missing --secret %s; got %v", want, args)
}

func TestDepSecretInRunArgsNoTarget(t *testing.T) {
	args := deploy.RunArgs(depCfg(), deploy.RunOpts{Image: "img", ConfigSource: "c"})
	for i, a := range args {
		if a == "--secret" && i+1 < len(args) {
			v := args[i+1]
			if strings.HasPrefix(v, "sag-dep-") && strings.Contains(v, "target=") {
				t.Fatalf("dep secret must not have target= parameter; got %q", v)
			}
		}
	}
}

func TestDepSecretInQuadlet(t *testing.T) {
	out := deploy.Quadlet(depCfg(), deploy.RunOpts{Image: "img", ConfigSource: "c", RestartPolicy: "on-failure"})
	want := "Secret=sag-dep-bastion.sso,type=mount,uid=65532,mode=0400"
	if !strings.Contains(out, want) {
		t.Fatalf("Quadlet missing %q; got:\n%s", want, out)
	}
}

func TestNonAWSSSMDepNotInSecretNames(t *testing.T) {
	cfg := &config.Config{
		Dependencies: map[string]config.Dependency{
			"other": {Kind: "other"},
		},
	}
	names := deploy.DepSecretNames(cfg)
	for _, n := range names {
		if strings.Contains(n, "other") {
			t.Fatalf("DepSecretNames must not include non-aws-ssm dep: %v", names)
		}
	}
}

func TestNoDepSecretInRunArgsAndQuadletWithoutAWSSSMDep(t *testing.T) {
	cfgs := []*config.Config{
		{
			Server: config.Server{
				TLSCert: config.SecretRef("sag-tls-cert"),
				TLSKey:  config.SecretRef("sag-tls-key"),
			},
		},
		{
			Dependencies: map[string]config.Dependency{
				"other": {Kind: "other"},
			},
		},
	}

	for _, cfg := range cfgs {
		args := deploy.RunArgs(cfg, deploy.RunOpts{Image: "img", ConfigSource: "c"})
		for i, a := range args {
			if a == "--secret" && i+1 < len(args) && strings.HasPrefix(args[i+1], "sag-dep-") {
				t.Errorf("RunArgs must not contain sag-dep-* secret; got %v", args)
			}
		}

		quadlet := deploy.Quadlet(cfg, deploy.RunOpts{Image: "img", ConfigSource: "c", RestartPolicy: "on-failure"})
		if strings.Contains(quadlet, "sag-dep-") {
			t.Errorf("Quadlet must not contain sag-dep- when no aws-ssm dep:\n%s", quadlet)
		}
	}
}
