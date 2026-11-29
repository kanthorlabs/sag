package config

import (
	"path/filepath"
	"testing"

	_ "github.com/kanthorlabs/sag/internal/dep/awsssm"
)

func TestDepRejectsMultipleVia(t *testing.T) {
	mustReject(t,
		minimal+`    via: [dep-a, dep-b]
`,
		"via accepts at most one dependency in this version",
	)
}

func TestDepViaUnknownDepRejected(t *testing.T) {
	mustReject(t,
		minimal+`    via: [nonexistent]
`,
		"via references unknown dependency nonexistent",
	)
}

func TestDepKindRequired(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    target: i-0abc
    region: us-east-1
    profile: myprofile
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "dependency dep-a: kind is required")
}

func TestDepUnknownKindRejected(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: unknown-kind
    target: i-0abc
    region: us-east-1
    profile: myprofile
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "dependency dep-a: unknown kind unknown-kind")
}

func TestDepTargetRequired(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    region: us-east-1
    profile: myprofile
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "dependency dep-a: target is required")
}

func TestDepRegionRequired(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0abc
    profile: myprofile
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "dependency dep-a: region is required")
}

func TestDepProfileRequired(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0abc
    region: us-east-1
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "dependency dep-a: profile is required")
}

func TestDepViaOnDepRejected(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0abc
    region: us-east-1
    profile: myprofile
    via: dep-b
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "dependency dep-a: via on a dependency is not supported in this version")
}

func TestDepNamePatternRejected(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  _badname:
    kind: aws-ssm
    target: i-0abc
    region: us-east-1
    profile: myprofile
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "name must match")
}

func TestDepUnknownFieldRejected(t *testing.T) {
	cfg := `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  dep-a:
    kind: aws-ssm
    target: i-0abc
    region: us-east-1
    profile: myprofile
    unknown_field: oops
resources:
  main:
    kind: postgres
    connection: secret:sag-main
    agents: [agent-a]
`
	mustReject(t, cfg, "dependency dep-a: unknown field unknown_field")
}

func TestDepValidConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("testdata", "dp-ac1-valid-dep.yaml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	dep, ok := cfg.Dependencies["prod-bastion"]
	if !ok {
		t.Fatal("expected prod-bastion dependency")
	}
	if dep.Kind != "aws-ssm" || dep.Target != "i-0abc123def456" || dep.Region != "us-east-1" || dep.Profile != "myprofile" {
		t.Fatalf("unexpected dep fields: %+v", dep)
	}
	res := cfg.Resources["orders"]
	if len(res.Via) != 1 || res.Via[0] != "prod-bastion" {
		t.Fatalf("expected orders via [prod-bastion]; got %v", res.Via)
	}
}
