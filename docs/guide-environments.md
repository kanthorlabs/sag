# Guide: Managing credentials for multiple environments and tenants

This guide shows how to use the mechanisms SAG already has to run two tenants (`acme` and `globex`) in two environments (staging and production) on one SAG instance.

---

## 1. Layout rules

Apply these rules before you create any credential.

| Dimension | Rule |
|---|---|
| **Secret storage** | One group per tenant and environment. Set `writable: false` when a tenant team owns the item and writes keys into it themselves. Use a Podman group for personal secrets. |
| **Network** | One `aws-ssm` dependency per environment, each with its own named AWS profile. The profile maps to its own SSO account and role, so staging and production never share a session. |
| **Access** | One JWT `sub` per trust level. Add each `sub` to `resources.<name>.agents`. Use a less-privileged sub for staging (`claude-code-staging`) and a separate sub for production (`claude-code-prod`). |
| **Agent config** | Give each tenant its own Claude Code configuration directory through `CLAUDE_CONFIG_DIR`. Run `sag agent setup claude-code --sub <sub>` once per directory. |
| **Naming** | Name each resource `<tenant>-<env>-<db>`. Start the description with `PRODUCTION` for every production resource. |
| **Limits** | Set stricter `limits` and `redact` on production resources than on staging. |
| **Read-only** | All queries are read-only in every environment. SAG enforces this regardless of naming or limits. |

---

## 2. Complete `sag.yaml` and setup commands

### 2.1 Configuration file

```yaml
version: 1

server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key

auth:
  version: 1

storage:
  aws:
    region: eu-central-1
    credentials: secret:sag-aws-credentials
  groups:
    acme-staging:
      backend: aws-sm
      item: sag/groups/acme-staging
    acme-prod:
      backend: aws-sm
      item: sag/groups/acme-prod
      writable: false
    globex-staging:
      backend: aws-sm
      item: sag/groups/globex-staging
    globex-prod:
      backend: aws-sm
      item: sag/groups/globex-prod
      writable: false

dependencies:
  bastion-staging:
    kind: aws-ssm
    target: i-0123456789abcdef0
    region: eu-central-1
    profile: sag-staging
  bastion-prod:
    kind: aws-ssm
    target: i-0fedcba9876543210
    region: eu-central-1
    profile: sag-prod

defaults:
  limits:
    max_rows: 100
    statement_timeout: 15s

resources:

  acme-staging-orders:
    kind: postgres
    description: acme staging — orders database
    connection: aws-sm:sag/groups/acme-staging#acme-staging-orders.conn
    via: [bastion-staging]
    agents: [claude-code-staging]
    limits:
      max_rows: 500

  acme-prod-orders:
    kind: postgres
    description: PRODUCTION acme — orders database
    connection: aws-sm:sag/groups/acme-prod#acme-prod-orders.conn
    via: [bastion-prod]
    agents: [claude-code-prod]
    limits:
      max_rows: 100
      statement_timeout: 10s
    redact:
      columns: ["*email*", "*phone*", "*address*"]

  globex-staging-analytics:
    kind: postgres
    description: globex staging — analytics database
    connection: aws-sm:sag/groups/globex-staging#globex-staging-analytics.conn
    via: [bastion-staging]
    agents: [claude-code-staging]
    limits:
      max_rows: 500

  globex-prod-analytics:
    kind: postgres
    description: PRODUCTION globex — analytics database
    connection: aws-sm:sag/groups/globex-prod#globex-prod-analytics.conn
    via: [bastion-prod]
    agents: [claude-code-prod]
    limits:
      max_rows: 100
      statement_timeout: 10s
    redact:
      columns: ["*email*", "*revenue*"]
```

Profile mode: run `sag storage login` to create the SSO secret.

```yaml
storage:
  aws:
    region: eu-central-1
    profile: my-sso-profile
  groups:
    acme-staging:
      backend: aws-sm
      item: sag/groups/acme-staging
    acme-prod:
      backend: aws-sm
      item: sag/groups/acme-prod
      writable: false
    globex-staging:
      backend: aws-sm
      item: sag/groups/globex-staging
    globex-prod:
      backend: aws-sm
      item: sag/groups/globex-prod
      writable: false
```

### 2.2 Dependency setup

Log in to each SSO profile first, then register the bastions.

```sh
aws sso login --profile sag-staging
sag credential create bastion-staging \
  --kind aws-ssm \
  --target i-0123456789abcdef0 \
  --region eu-central-1 \
  --profile sag-staging

aws sso login --profile sag-prod
sag credential create bastion-prod \
  --kind aws-ssm \
  --target i-0fedcba9876543210 \
  --region eu-central-1 \
  --profile sag-prod
```

### 2.3 Credential setup

Each command reads the DSN from standard input. Pass it through a pipe from your password manager. Never type a DSN on the command line.

```sh
# acme staging — the group is writable, so SAG writes the key
your-password-manager get acme-staging-orders-dsn | \
  sag credential create acme-staging-orders \
    --kind postgres \
    --group acme-staging \
    --agent claude-code-staging \
    --description "acme staging — orders database" \
    --via bastion-staging \
    --stdin

# acme production — the group is read-only; the acme team wrote the key
sag credential create acme-prod-orders \
  --kind postgres \
  --group acme-prod \
  --existing-key acme-prod-orders.conn \
  --agent claude-code-prod \
  --description "PRODUCTION acme — orders database" \
  --via bastion-prod

# globex staging
your-password-manager get globex-staging-analytics-dsn | \
  sag credential create globex-staging-analytics \
    --kind postgres \
    --group globex-staging \
    --agent claude-code-staging \
    --description "globex staging — analytics database" \
    --via bastion-staging \
    --stdin

# globex production — read-only group
sag credential create globex-prod-analytics \
  --kind postgres \
  --group globex-prod \
  --existing-key globex-prod-analytics.conn \
  --agent claude-code-prod \
  --description "PRODUCTION globex — analytics database" \
  --via bastion-prod
```

### 2.4 Agent setup per tenant

Each tenant gets its own Claude Code configuration directory. Set `CLAUDE_CONFIG_DIR` before running agent setup.

```sh
# Staging agents — both tenants share the staging sub
CLAUDE_CONFIG_DIR=~/.claude-staging \
  sag agent setup claude-code \
    --sub claude-code-staging \
    --deny-rules yes

# Production agents — separate sub, separate config directory
CLAUDE_CONFIG_DIR=~/.claude-prod \
  sag agent setup claude-code \
    --sub claude-code-prod \
    --deny-rules yes
```

Restart Claude Code in each directory after setup. Each directory holds its own JWT and trusts the same `~/.config/sag/ca.pem`.

### 2.5 Issue JWTs

```sh
sag jwt generate claude-code-staging
sag jwt generate claude-code-prod
```

Run each command on a terminal. SAG stores no JWT; copy each one to the agent setup prompt when asked.

### 2.6 Test each resource

```sh
sag resource test acme-staging-orders
sag resource test acme-prod-orders
sag resource test globex-staging-analytics
sag resource test globex-prod-analytics
```

---

## 3. Cross-account tenant groups

A tenant in another AWS account can share credentials through a Secrets Manager item that SAG's IAM role can read. Use a full ARN as the `item` value. The region of the ARN must equal `storage.aws.region`.

```yaml
storage:
  aws:
    region: eu-central-1
    credentials: secret:sag-aws-credentials
  groups:
    partner-prod:
      backend: aws-sm
      item: arn:aws:secretsmanager:eu-central-1:210987654321:secret:partner/sag-shared
      writable: false
```

Profile mode: run `sag storage login` to create the SSO secret.

```yaml
storage:
  aws:
    region: eu-central-1
    profile: my-sso-profile
  groups:
    partner-prod:
      backend: aws-sm
      item: arn:aws:secretsmanager:eu-central-1:210987654321:secret:partner/sag-shared
      writable: false
```

The group must be `writable: false`. SAG never writes into a cross-account item.

Register the resource with `--existing-key`:

```sh
sag credential create partner-prod-reports \
  --kind postgres \
  --group partner-prod \
  --existing-key partner-prod-reports.conn \
  --agent claude-code-prod \
  --description "PRODUCTION partner — reports database" \
  --via bastion-prod
```

The tenant in account `210987654321` grants access through two policies.

**Secrets Manager resource policy** (attached to the secret `partner/sag-shared` in account `210987654321`):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "AllowSAGRead",
      "Effect": "Allow",
      "Principal": {
        "AWS": "arn:aws:iam::123456789012:role/sag-prod-role"
      },
      "Action": [
        "secretsmanager:GetSecretValue",
        "secretsmanager:DescribeSecret"
      ],
      "Resource": "*"
    }
  ]
}
```

**KMS key policy addition** (on the KMS key that encrypts the secret in account `210987654321`):

```json
{
  "Sid": "AllowSAGDecrypt",
  "Effect": "Allow",
  "Principal": {
    "AWS": "arn:aws:iam::123456789012:role/sag-prod-role"
  },
  "Action": "kms:Decrypt",
  "Resource": "*",
  "Condition": {
    "StringEquals": {
      "kms:ViaService": "secretsmanager.eu-central-1.amazonaws.com",
      "kms:CallerAccount": "123456789012"
    }
  }
}
```

Replace `123456789012` with your SAG account and `sag-prod-role` with the IAM role that SAG uses when it calls `GetSecretValue`.

---

## 5. Run more than one instance

Each instance uses a separate config dir, container name, volume, secrets, and port. This separates two tenants or two environments into two independent SAG processes on one machine.

### Create a config dir and a `sag.yaml`

```sh
mkdir -p ~/.config/sag-prod
```

Write `~/.config/sag-prod/sag.yaml`:

```yaml
instance:
  name: sag-prod
  port: 9443
```

The name must match `^[a-z][a-z0-9-]{0,30}$`. Every host-visible identifier uses the name: container, volume, secret prefix, MCP server key, and skill file path.

### Bootstrap and register credentials

```sh
SAG_CONFIG_DIR=~/.config/sag-prod sag bootstrap
SAG_CONFIG_DIR=~/.config/sag-prod sag credential create <name> --kind postgres --agent claude-code
```

### Set up agents

```sh
SAG_CONFIG_DIR=~/.config/sag-prod sag agent setup claude-code
```

Agent setup writes the MCP server key `sag-prod`, allow rules `mcp__sag-prod__*`, and the skill file at `~/.claude/skills/sag-prod/SKILL.md`. Both instances run in parallel. Each tailnet port and each MCP server key remain distinct.

---

## 4. What SAG does not do

- **One SAG instance for all tenants.** One container and one audit file serve every resource. There is no per-tenant process or per-tenant log file.
- **No per-group AWS credentials.** Every `aws-sm` group uses the credentials in `storage.aws`. SAG does not support a different IAM identity for each group.
- **No per-group AWS region.** Every `aws-sm` group uses `storage.aws.region`. A cross-account ARN must name the same region.
- **No write access.** SAG enforces read-only on every query in every environment. No `sag.yaml` key turns off this control.
