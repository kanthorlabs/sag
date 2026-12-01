package config

import (
	"strings"
	"testing"
)

const arnItem = "arn:aws:secretsmanager:us-east-1:123456789012:secret:billing/shared/dsns-AbCdEf"

func TestGroupConfigCheckRejects(t *testing.T) {
	base := `
version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
  allowed_origins: []
auth:
  token_lifetime: 8760h
preflight:
  recheck_interval: 10m
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-credentials
`

	validFull := base + `
  default_group: personal
  groups:
    personal:
      backend: podman
      item: sag-group-personal
    team:
      backend: aws-sm
      item: sag/groups/team
    infra:
      backend: podman
      item: sag-group-infra
      writable: false
resources:
  orders:
    kind: postgres
    agents: [claude]
    connection: secret:sag-group-personal#orders.conn
  users:
    kind: postgres
    agents: [claude]
    connection: aws-sm:sag/groups/team#users.conn
  infra-db:
    kind: postgres
    agents: [claude]
    connection: secret:sag-group-infra#infra-db.conn
`

	_, err := Parse([]byte(validFull))
	if err != nil {
		t.Fatalf("valid full config: %v", err)
	}

	validARN := base + `
  groups:
    billing:
      backend: aws-sm
      item: ` + arnItem + `
      writable: false
resources:
  billing-db:
    kind: postgres
    agents: [claude]
    connection: aws-sm:` + arnItem + `#billing-db.conn
`
	_, err = Parse([]byte(validARN))
	if err != nil {
		t.Fatalf("valid ARN group config: %v", err)
	}

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "group name invalid",
			yaml: base + `
  groups:
    Bad_Name:
      backend: podman
      item: sag-group-bad
`,
			wantErr: "group name must match",
		},
		{
			name: "backend missing",
			yaml: base + `
  groups:
    mygroup:
      item: sag-group-my
`,
			wantErr: "backend: is required",
		},
		{
			name: "backend invalid",
			yaml: base + `
  groups:
    mygroup:
      backend: redis
      item: sag-group-my
`,
			wantErr: "must be podman or aws-sm",
		},
		{
			name: "item missing",
			yaml: base + `
  groups:
    mygroup:
      backend: podman
`,
			wantErr: "item: is required",
		},
		{
			name: "item pattern invalid",
			yaml: base + `
  groups:
    mygroup:
      backend: podman
      item: "!!bad!!"
`,
			wantErr: "item: must match",
		},
		{
			name: "item duplicate",
			yaml: base + `
  groups:
    alpha:
      backend: podman
      item: sag-group-shared
    beta:
      backend: podman
      item: sag-group-shared
`,
			wantErr: "duplicates the item of group",
		},
		{
			name: "aws-sm group without storage.aws",
			yaml: `
version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
  allowed_origins: []
auth:
  token_lifetime: 8760h
preflight:
  recheck_interval: 10m
storage:
  groups:
    team:
      backend: aws-sm
      item: sag/groups/team
`,
			wantErr: "region and credentials or profile are required when an aws-sm group is declared",
		},
		{
			name: "default_group unknown",
			yaml: base + `
  default_group: nonexistent
  groups:
    mygroup:
      backend: podman
      item: sag-group-my
`,
			wantErr: "names no group in storage.groups",
		},
		{
			name: "grouped ref item not matching any group",
			yaml: base + `
  groups:
    mygroup:
      backend: podman
      item: sag-group-my
resources:
  orders:
    kind: postgres
    agents: [claude]
    connection: secret:sag-group-other#orders.conn
`,
			wantErr: "is not the item of a declared podman group",
		},
		{
			name: "grouped ref wrong key in writable group",
			yaml: base + `
  groups:
    mygroup:
      backend: podman
      item: sag-group-my
resources:
  orders:
    kind: postgres
    agents: [claude]
    connection: secret:sag-group-my#wrong.conn
`,
			wantErr: "key must be orders.conn in writable group",
		},
		{
			name: "grouped ref in tls_ca rejected",
			yaml: base + `
  groups:
    mygroup:
      backend: podman
      item: sag-group-my
resources:
  orders:
    kind: postgres
    agents: [claude]
    connection: secret:sag-res-orders.conn
    tls_ca: secret:sag-group-my#orders.conn
`,
			wantErr: "a group reference is allowed only in connection",
		},
		{
			name: "group key pattern invalid",
			yaml: base + `
  groups:
    mygroup:
      backend: podman
      item: sag-group-my
resources:
  orders:
    kind: postgres
    agents: [claude]
    connection: secret:sag-group-my#INVALID_KEY
`,
			wantErr: "group key must match",
		},
		{
			name: "ARN item writable true rejected",
			yaml: base + `
  groups:
    billing:
      backend: aws-sm
      item: ` + arnItem + `
`,
			wantErr: "an ARN item requires writable: false",
		},
		{
			name: "ARN item region mismatch",
			yaml: base + `
  groups:
    billing:
      backend: aws-sm
      item: arn:aws:secretsmanager:us-west-2:123456789012:secret:billing/dsns-AbCdEf
      writable: false
`,
			wantErr: "ARN region us-west-2 differs from storage.aws.region",
		},
		{
			name: "ARN item with colon in connection parses correctly rejected when no group declared",
			yaml: base + `
resources:
  billing-db:
    kind: postgres
    agents: [claude]
    connection: aws-sm:` + arnItem + `#billing-db.conn
`,
			wantErr: "is not the item of a declared aws-sm group",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatal("want error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}
