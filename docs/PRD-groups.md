# SAG Secret Groups: PRD

| Field | Value |
|---|---|
| Owner | Aelita |
| Status | Draft v1 |
| Date | 2026-11-29 |
| Base | `docs/PRD.md` rev 17, `docs/PRD-devx.md` rev 9, `docs/PRD-deps.md` v2 |
| Decisions | D-sg-1 .. D-sg-10 (devx-decisions.md), section 12 of this document |

---

## 1. Scope

A secret group is one storage item that holds many small credentials. One item costs less than one item per credential on AWS Secrets Manager. Groups follow ownership boundaries: personal credentials, credentials of the own team, and credentials that another team shares.

**In scope:**

- Groups on the Podman backend and on the AWS Secrets Manager backend, through one interface.
- Grouped `connection` references of resources.
- `storage.groups` and `storage.default_group` in `sag.yaml`.
- `sag credential create --group` and `--existing-key`.
- Grouped keys in `sag credential delete`, `list` and `inspect`.
- Group reads in the daemon.

**Out of scope:**

- A group for `tls_ca`, for a server secret, for `storage.aws.credentials`, or for a dependency secret. These stay dedicated items.
- Per-group AWS region, credentials or KMS key. Every `aws-sm` group uses `storage.aws` (D-sg-9).
- A migrate command. A group create or group list command.
- Deletion of a group item by SAG.

---

## 2. Model

- A group item is a Podman secret or an AWS Secrets Manager secret.
- The value of a group item is one flat JSON object. Each field name is a key. Each field value is a JSON string that holds one credential value.

```json
{
  "orders.conn": "<credential value>",
  "users.conn": "<credential value>"
}
```

- A value that is not a JSON object, or a field value that is not a JSON string, is invalid. The fixed error text is `group item <item>: invalid JSON`.
- An empty group is `{}`.
- The item has one label: `sag.group=<group>`. It has no per-key label or tag. On AWS, `sag.group` is the only tag.
- Ownership of a key comes only from `sag.yaml` (section 5.2). SAG never reads ownership from the item value.
- A key matches `^[a-z][a-z0-9._-]{0,63}$`.

---

## 3. `sag.yaml` schema

### 3.1 Groups

```yaml
storage:
  aws:
    region: eu-central-1
    credentials: secret:sag-aws-credentials
  default_group: team
  groups:
    personal:
      backend: podman
      item: sag-group-personal
    team:
      backend: aws-sm
      item: sag/groups/team
    shared-billing:
      backend: aws-sm
      item: billing/shared/dsns
      writable: false
```

Fields of `storage.groups.<group>`:

| Field | Required | Value |
|---|---|---|
| `backend` | yes | `podman` or `aws-sm` |
| `item` | yes | Podman: `^[A-Za-z0-9][A-Za-z0-9_.-]{0,252}$`. AWS: either `^[A-Za-z0-9/_+=.@-]{1,512}$` or a full Secrets Manager ARN `arn:<partition>:secretsmanager:<region>:<12 digits>:secret:<name>`. An ARN item must have `writable: false` (G-D8). |
| `writable` | no | Boolean. Default `true`. When `false`, SAG never writes into the item. |

- A group name matches `^[a-z][a-z0-9-]{0,62}$`.
- `storage.default_group` is optional. It names a group of `storage.groups`.

### 3.2 References

| Backend | Dedicated reference | Grouped reference |
|---|---|---|
| Podman | `secret:<name>` | `secret:<item>#<key>` |
| AWS | `aws-sm:<name>` | `aws-sm:<item>#<key>` |

- A grouped reference is valid only in `resources.<name>.connection`.
- Every existing reference stays valid.

### 3.3 `sag config check` additions

`sag config check` gives exit 1 and these exact texts. The format of each line is the existing `<path>: <text>` format.

| Rule | Path | Text |
|---|---|---|
| Group name does not match the pattern | `storage.groups.<group>` | `group name must match ^[a-z][a-z0-9-]{0,62}$` |
| `backend` is absent | `storage.groups.<group>.backend` | `is required` |
| `backend` is another value | `storage.groups.<group>.backend` | `must be podman or aws-sm` |
| `item` is absent | `storage.groups.<group>.item` | `is required` |
| `item` does not match the pattern of its backend | `storage.groups.<group>.item` | `must match <pattern>` |
| An `aws-sm` ARN item without `writable: false` | `storage.groups.<group>.item` | `an ARN item requires writable: false` |
| An `aws-sm` ARN item whose region differs from `storage.aws.region` | `storage.groups.<group>.item` | `ARN region <r> differs from storage.aws.region` |
| Two groups have the same `item` and `backend` | `storage.groups.<group>.item` | `duplicates the item of group <other>` |
| An `aws-sm` group without `storage.aws.region` and `storage.aws.credentials` or `storage.aws.profile` | `storage.aws` | `region and credentials or profile are required when an aws-sm group is declared (group <group>)` |
| `default_group` names no declared group | `storage.default_group` | `names no group in storage.groups` |
| A grouped reference whose item is not the item of a declared group with the same backend | `resources.<name>.connection` | `item <item> is not the item of a declared <backend> group` |
| A grouped reference in a writable group with a key other than `<name>.conn` | `resources.<name>.connection` | `key must be <name>.conn in writable group <group>` |
| A grouped reference in `tls_ca` | `resources.<name>.tls_ca` | `a group reference is allowed only in connection` |
| A key that does not match the key pattern | `resources.<name>.connection` | `group key must match ^[a-z][a-z0-9._-]{0,63}$` |

- For the "duplicates" rule, report the group whose name sorts second.
- An unknown field under `storage.groups.<group>` uses the existing unknown field error. Thus `region` and `credentials` under a group are errors.
- `server.tls_cert`, `server.tls_key` and `storage.aws.credentials` accept no `#`.

---

## 4. Interface

### 4.1 `GroupStorage`

Package `internal/secret` defines one more interface. The Podman backend and the AWS backend implement it. A later backend implements it to support groups.

```go
var ErrConflict = errors.New("secret group version conflict")

type GroupStorage interface {
	SecureStorage
	ReadGroup(ctx context.Context, item string) (blob []byte, token string, err error)
	WriteGroup(ctx context.Context, item, token string, blob []byte, labels map[string]string) error
	InitGroup(ctx context.Context, item string, labels map[string]string) error
}
```

| Operation | Contract |
|---|---|
| `ReadGroup` | Return the current value and an opaque version token. Return `ErrNotFound` when the item does not exist. Only `GroupEditor` calls it. |
| `WriteGroup` | Store `blob` only when the current version token equals `token`. Otherwise return `ErrConflict` and change nothing. Apply `labels` to the item. |
| `InitGroup` | Create the item with the value `{}` and `labels`. Return nil when the item exists. |
| `Metadata` | The `SecureStorage` operation on the item name. It never reads the value. |
| `Load` | The `SecureStorage` operation on the item name. The daemon path. |

- The `SecureStorage` interface does not change.
- The exception of section 4.3 applies to `ReadGroup`.

### 4.2 `GroupEditor`

`GroupEditor` in `internal/secret` holds the backend-neutral logic once.

```go
type GroupEditor struct{ /* storage GroupStorage, group name, clock, sleep */ }

func (m *GroupEditor) AddKey(ctx context.Context, item, key string, value Credential) error
func (m *GroupEditor) RemoveKey(ctx context.Context, item, key string) error
```

`AddKey`:

1. `ReadGroup`. On `ErrNotFound`, call `InitGroup`, then `ReadGroup` again.
2. Decode the value. An invalid value gives `group item <item>: invalid JSON`.
3. When the key exists, return `ErrExists`.
4. Add the key. Encode the object.
5. When the encoded value is longer than 65536 bytes, return `group <group> would exceed 64 KiB; use a dedicated secret or split the group`. No write call occurs.
6. `WriteGroup` with the token of step 1 and the label `sag.group=<group>`.
7. On `ErrConflict`, wait and start again at step 1.

`RemoveKey`:

1. `ReadGroup`. On `ErrNotFound`, return nil.
2. Decode the value. An invalid value gives `group item <item>: invalid JSON`.
3. When the key is absent, return nil.
4. Remove the key. The last removal leaves `{}`. `RemoveKey` never deletes the item.
5. `WriteGroup` with the token of step 1 and the label `sag.group=<group>`.
6. On `ErrConflict`, wait and start again at step 1.

Common rules:

- At most 5 attempts. The wait before attempt n+1 is a random value in [d/2, d], with d = 100 ms × 2^(n-1), at most 2 s.
- After 5 conflicts, return `group <group>: concurrent update; try again`.
- `GroupEditor` sets every byte of each decoded and encoded buffer to zero before it returns.
- The caller holds `<cfg>/lock` for the whole operation.

### 4.3 Host read exception

PRD-devx 11.1 states that host commands never call `Load`. This exception applies:

- `GroupEditor.AddKey` and `GroupEditor.RemoveKey` read the group value on the host through `ReadGroup`. No other host code path reads a value.
- A group value, a key value, and a part of either never go to a log, an error, a format call, standard output, or standard error.
- `list` and `inspect` never call `ReadGroup` or `Load`.

### 4.4 Podman implementation

| Operation | Method |
|---|---|
| `ReadGroup` | `podman secret inspect --showsecret <item>`, without `--format`. Decode the JSON array. The value is the field `SecretData`. The token is the field `UpdatedAt` as text. |
| `WriteGroup` | `podman secret inspect <item>` without `--showsecret`. When `UpdatedAt` differs from `token`, return `ErrConflict`. Otherwise run `podman secret create --replace --label <k>=<v> ... <item> -` with the value on standard input. Pass every label on every call. |
| `InitGroup` | `podman secret create --label sag.group=<group> <item> -` with `{}` on standard input. The error "secret name in use" gives nil. |

- The struct that decodes `SecretData` is used only in `ReadGroup`. The struct `rawSecret` does not change.
- `--showsecret` occurs in exactly one non-test source file: the file of the Podman `ReadGroup`. This changes DX-AC33 (section 11).
- A running container keeps the old value of a replaced secret. `podman restart` also keeps it. SAG never uses `podman restart`. Every group write by `create` or `delete` is followed by `sag service start`, which creates a new container.

### 4.5 AWS implementation

| Operation | Method |
|---|---|
| `ReadGroup` | `GetSecretValue` with `VersionStage` `AWSCURRENT`. The value is `SecretString`. The token is `VersionId`. |
| `WriteGroup` | 1. `PutSecretValue` with `SecretString`, a new random `ClientRequestToken`, and `VersionStages` `["SAGPENDING"]`. The result is version W. 2. `UpdateSecretVersionStage` with `VersionStage` `AWSCURRENT`, `MoveToVersionId` W, and `RemoveFromVersionId` `token`. `InvalidParameterException` or `InvalidRequestException` from step 2 gives `ErrConflict`. The tags persist on the item, so `labels` needs no call. |
| `InitGroup` | `CreateSecret` with `SecretString` `{}` and the tag `sag.group=<group>`. `ResourceExistsException` gives nil. |

- The interface of the AWS client in `internal/secret/awssm` adds `PutSecretValue` and `UpdateSecretVersionStage`.
- Each call has a timeout of 10 s.
- A write never moves `AWSCURRENT` before step 2.
- When `item` is a full Secrets Manager ARN, the AWS SDK accepts it as `SecretId` in every call. `ReadGroup`, `Metadata`, and `Load` work without change. `InitGroup` and `WriteGroup` are never called for an ARN item because `config check` requires `writable: false` (G-D8).

---

## 5. CLI

### 5.1 `sag credential create`

Synopsis additions:

```
sag credential create <name> --kind <kind> --agent <sub>... [--group <group>] [--existing-key <key>] ...
```

Group selection:

| Flags | Result |
|---|---|
| `--group <g>` | Grouped into `<g>`. The backend comes from the group. |
| `--backend <b>` | Dedicated. Existing behaviour. |
| Neither, `storage.default_group` set | Grouped into the default group. |
| Neither, no default group | Dedicated on the default backend. Existing behaviour. |
| `--group` and `--backend` | Exit 2: `--group and --backend are mutually exclusive`. |

Validation additions to PRD-devx 7.4. The first failure gives exit 1, except where stated.

- After rule 2: the selected group exists in `storage.groups`. Otherwise: `group <g> not found in storage.groups`.
- After rule 2: a group with `writable: false` needs `--existing-key`. Otherwise: `group <g> is read-only; use --existing-key <key>`.
- After rule 2: `--existing-key` needs a selected group with `writable: false`. Otherwise: `--existing-key needs a read-only group`.
- After rule 2: the value of `--existing-key` matches the key pattern. Otherwise: `group key must match ^[a-z][a-z0-9._-]{0,63}$`.
- Rule 3 for a grouped create checks only the CA secret. The key check is step 3 of `AddKey`.
- Rule 6 also applies to an `aws-sm` group.

Effects of a grouped create (writable group), under `<cfg>/lock`:

1. `AddKey(<item>, <name>.conn, <value>)`. `ErrExists` gives exit 1: `key <name>.conn exists in group <g>; run sag credential delete <name>`.
2. If `--tls-ca` is present, `Put` the CA secret in the backend of the group, as PRD-devx 7.5 states.
3. Add `resources.<name>` with `connection: <prefix>:<item>#<name>.conn`.
4. Run `sag service start`.

- On a failure in steps 2 to 4, `create` restores `sag.yaml`, calls `RemoveKey` for the key of step 1, and deletes the CA secret of this call.
- The output line does not change.

Effects of `--existing-key <key>` (read-only group):

- `create` skips rules 8 to 11 of PRD-devx 7.4. It reads no value and writes no group item.
- `create` writes `resources.<name>` with `connection: <prefix>:<item>#<key>`, then runs `sag service start`.
- The output is `resource <name> created; SAG restarted; run sag resource test <name>`.

### 5.2 Ownership

- A resource owns a grouped key when its `sag.yaml` entry references the key and the group is writable.
- A resource never owns a key in a group with `writable: false`.
- A resource never owns a group item.

### 5.3 `sag credential delete`

Changes to PRD-devx 9.3:

- Step 2 finds a grouped key from the `connection` reference of the `sag.yaml` entry. It does not read the group.
- Step 3 prints the grouped reference with the owned secret names.
- Step 8 calls `RemoveKey` for an owned grouped key.
- Step 9 prints `skip <reference> in read-only group <g>; not removed` for a key in a read-only group.
- The pending record of an interrupted delete gets the field `owned_group_refs`, a list of the owned grouped references. `delete` writes it together with `unowned`. A second `delete` reads the references from the record, not from a label search, and calls `RemoveKey` again. `RemoveKey` of an absent key is a no-op.

### 5.4 `sag credential list` and `inspect`

For a grouped reference:

| Field | Value |
|---|---|
| `secrets[].name` | The reference without the prefix: `<item>#<key>` |
| `secrets[].backend` | The backend of the group |
| `secrets[].role` | `connection` |
| `secrets[].exists` | `Metadata` of the item. `null` when the backend is unreachable. It does not prove that the key exists. |
| `secrets[].owned` | Section 5.2: `true` when the `connection` of the `sag.yaml` entry names this key and the group is writable. `list` never derives it from a backend label for a grouped reference. |
| `secrets[].created_at` | The creation time of the item |
| `secrets[].mounted` | Podman only: the item is in the secret list of the container |

- The JSON object keeps exactly the fields of PRD-devx 8.
- `list` and `inspect` make no `ReadGroup`, `--showsecret`, `GetSecretValue` or `Load` call.

---

## 6. Daemon

### 6.1 Podman groups

- `Config.SecretNames` and `deploy.SecretMounts` return the item of each grouped `secret:` reference, once.
- The daemon reads each group item at start with `secret.Load`, as PRD 6 states.
- Before the scrubber starts, the daemon decodes each group item that a resource references, once per item. It adds one credential per referenced key under the name `<item>#<key>`.
- The scrubber gets every extracted value. The scrubber rules for a connection value apply, so the password part is also scrubbed.
- After the extraction, the daemon sets every byte of the group item value to zero and removes the item from the credential map. The scrubber never gets the item value.
- An invalid group value or an absent key makes only the resources of that reference unavailable. Every other resource is served.
- An absent group item stops the daemon start through the existing `secret.Load` path, as for an absent dedicated Podman secret.

### 6.2 AWS groups

- The background open of PRD-devx 11.4 reads a grouped `aws-sm:` reference with `Load` of the item, then extracts the key.
- The daemon reads one item at most once per 30 s. Opens that run inside that window share the value. Two resources in one group that open at start cause exactly one `GetSecretValue` call.
- The open retry of PRD 9.1 (every 60 s) reads the item again.
- The scrubber gets each extracted value at the time of the read.
- After the extraction, the daemon sets every byte of the item value to zero. The 30 s window shares the extracted key values, not the item value.
- An unreachable item, an invalid value, or an absent key makes only the resources of that reference unavailable.

### 6.3 In-container commands

- Every command in the container that resolves a resource credential applies the rules of 6.1 and 6.2. This includes `sag resource test` and each path that builds a resource target from `sag.yaml`.
- These commands read a Podman group item from `/run/secrets/<item>` and an AWS group item with `Load` of the item, then extract the key. They zero the item value after the extraction.

### 6.4 Log events

- For each grouped resource, the daemon logs one line `group load` with the fields `resource`, `group_item` and `group_key` when it extracts the key.
- When the key is absent, the daemon logs `group key missing` with the same fields and marks the resource unavailable.
- When the value is invalid, the daemon logs `group item <item>: invalid JSON` at error level.
- No log field holds a value or a part of a value.

---

## 7. Teardown

- The e2e teardown and precondition check find group secrets with `podman secret ls --filter label=sag.group` and remove each result by its exact name.
- The e2e teardown deletes each LocalStack secret with the tag `sag.group`.
- The README states that an operator removes an AWS group item manually. SAG never deletes it.

---

## 8. Migration

No migrate command. The operator holds the value:

1. Run `sag credential delete <name>` for the dedicated credential.
2. Run `sag credential create <name> --group <g>` with the same value.
3. Run `sag resource test <name>`.

---

## 9. Security

- A group is a trust boundary. Every principal that can write the item is trusted for every resource in it.
- One value read of a group item yields every credential in it (R-sg-1).
- SAG never writes into a group with `writable: false`.
- IAM for the daemon key: `secretsmanager:GetSecretValue` on each referenced item.
- IAM for the host key on a writable group: `CreateSecret`, `GetSecretValue`, `PutSecretValue`, `UpdateSecretVersionStage`, `DescribeSecret` on the item, and `ListSecrets`.
- The host key reads the group value. This is the exception of section 4.3.

Residual risks:

- R-sg-1: the blast radius of actor T8 grows with group size. The limit is 64 KiB per item. Use smaller groups or dedicated secrets to reduce it.
- R-sg-2: the compare-and-swap between two machines on real AWS rests on the AWS API contract of `UpdateSecretVersionStage`. LocalStack 3.8.1 does not hold it under concurrent writers. One machine is safe through `<cfg>/lock`.
- R-sg-3: two SAG configuration directories on one machine that name the same Podman item race between the inspect and the replace of `WriteGroup`. `config check` cannot detect it across files.

---

## 10. Acceptance criteria

The PRD text wins over the plan and over the tests. A test that conflicts with this document is wrong.

| ID | Criterion | Environment | Layer |
|---|---|---|---|
| SG-AC1 | `sag config check` gives exit 1 and the exact text of section 3.3 for each rule of the table, with one `sag.yaml` fixture per rule. A valid file with one `podman` group, one `aws-sm` group, one `writable: false` group, `default_group`, and one grouped resource per group gives exit 0. | unit | 1 |
| SG-AC2 | `GroupEditor` against an in-memory fake `GroupStorage`: `AddKey` on an absent item calls `InitGroup` and stores `{"orders.conn":"v"}`. A second `AddKey` of the same key returns `ErrExists` and makes no write call. `RemoveKey` of the last key stores `{}` and never deletes the item. `RemoveKey` of an absent key makes no write call. Each write passes the label `sag.group=<group>`. | unit | 1 |
| SG-AC3 | `AddKey` on a group whose encoded value would be 65537 bytes returns the exact size error text and makes zero `WriteGroup` calls. At exactly 65536 bytes, the write occurs. | unit | 1 |
| SG-AC4 | A group value `[1]`, a value `{"a":1}`, and a value `not json` each give the exact text `group item <item>: invalid JSON` from `AddKey` and `RemoveKey`. The error text holds no byte of the value. | unit | 1 |
| SG-AC5 | Conflict retry: a fake returns `ErrConflict` on the first two `WriteGroup` calls. `AddKey` succeeds on attempt 3 and reads the group again before each attempt. A fake that always returns `ErrConflict` gives the exact text `group <group>: concurrent update; try again` after exactly 5 write attempts. The waits are inside [d/2, d] of section 4.2, observed through an injected sleep function. | unit | 1 |
| SG-AC6 | Concurrent writers: 5 goroutines call `AddKey` with different keys on one item of a fake `GroupStorage` that implements the compare-and-swap of section 4.1. After all return nil, the value holds all 5 keys. `go test -race` reports no race. | unit | 1 |
| SG-AC7 | Podman `GroupStorage` against real Podman: `InitGroup` creates the item with the label `sag.group=<g>`. `ReadGroup` returns `{}` and a token. `WriteGroup` with that token stores the new value, and the label `sag.group=<g>` is still on the item. `WriteGroup` with the old token returns `ErrConflict` and the value does not change. A second `InitGroup` returns nil. | integration (Podman) | 1 |
| SG-AC8 | `sag credential create orders --group personal` on a Podman group stores the key `orders.conn` in the item, writes `connection: secret:sag-group-personal#orders.conn`, and leaves the label `sag.group=personal` as the only label of the item. `sag credential create users --group personal` adds `users.conn` and keeps `orders.conn`. | e2e (Podman) | 1 |
| SG-AC9 | After SG-AC8, SAG serves both resources: `SELECT 1` through the MCP tool returns `1` for `orders` and for `users`. The `podman run` arguments and the Quadlet mount the item once. | e2e (Podman) | 1 |
| SG-AC10 | `sag credential delete orders` on a grouped resource removes `orders.conn` and keeps `users.conn`. `sag credential delete users` leaves the value `{}`, and the item still exists. A second `delete users` gives `resource users not found` and changes nothing. | e2e (Podman) | 1 |
| SG-AC27 | A grouped create with `--tls-ca` or an auto-detected RDS CA stores the CA secret as a dedicated item in the group backend with `sag.role: tls_ca`, writes a dedicated `tls_ca` reference in `sag.yaml`, and fails validation when the CA secret already exists. A service-start failure after the CA Put deletes the CA secret and removes the group key. | unit | 1 |
| SG-AC26 | `sag resource test <name>` exits 0 for a resource in a Podman group and for a resource in an `aws-sm` group (LocalStack). It exits 1 with a fixed text when the key is absent from the item. | e2e (Podman, LocalStack) | 2 |
| SG-AC25 | Interrupted delete: a delete of a grouped resource that stops after the `sag.yaml` change writes `owned_group_refs` with the grouped reference. A second `delete` removes the key from the group item. | unit | 1 |
| SG-AC11 | `sag credential list --json` and `inspect --json` of a grouped resource show the fields of section 5.4 with exactly the field set of PRD-devx 8. `owned` is `true` for a resource in a writable group and `false` for a resource in a read-only group. A recording `podman` runner and a recording AWS client see zero `--showsecret`, `GetSecretValue` and `Load` calls. The output holds no credential value. | unit | 1 |
| SG-AC12 | `--group` with `--backend` gives exit 2 and the exact text. An unknown group, a read-only group without `--existing-key`, and `--existing-key` on a writable group each give exit 1 and the exact text of section 5.1. No secret and no `sag.yaml` change exist after each failure. | unit | 1 |
| SG-AC13 | `default_group`: `create` without `--group` and without `--backend` groups the key into the default group. `create --backend podman` with a default group set creates the dedicated secret `sag-res-<name>.conn`. | unit | 1 |
| SG-AC14 | Rollback: a failed `sag service start` after a grouped `AddKey` restores `sag.yaml` and removes the key. The other keys of the group stay. | unit | 1 |
| SG-AC15 | Daemon Podman path: with two resources in one group and one dedicated resource, the daemon extracts both keys, registers each value and its password part with the scrubber, and opens all three. A third grouped resource whose key is absent is unavailable, logs `group key missing`, and the other three are served. An invalid group value makes only its resources unavailable. After the start, the credential map holds no entry for the group item, and the bytes of the loaded item value are zero. With the group item absent from the secrets directory, the daemon start fails with the secrets stage error. | unit | 1 |
| SG-AC16 | DX-AC33 as changed by section 11: `--showsecret` occurs in exactly one non-test source file, the Podman `ReadGroup` file. The test fails when a second non-test file contains it. | build check | 1 |
| SG-AC17 | e2e teardown removes a group secret by the label `sag.group`: a test creates `sag-group-e2e` with that label, runs teardown, and asserts that the secret is absent. | e2e (Podman) | 1 |
| SG-AC18 | `create --group <ro> --existing-key infra-db.conn` on a read-only group writes only the `sag.yaml` entry with `<prefix>:<item>#infra-db.conn`. Run it for a read-only `podman` group and a read-only `aws-sm` group. A recording `podman` runner and a recording AWS client see zero mutating calls and zero value reads. `create` reads nothing from standard input or the terminal. | unit | 1 |
| SG-AC19 | AWS `GroupStorage` against LocalStack 3.8.1: `InitGroup` creates the item with the tag `sag.group=<g>`. `ReadGroup` returns `{}` and the `VersionId`. `WriteGroup` with that token moves `AWSCURRENT` to the new value. `WriteGroup` with the old token returns `ErrConflict`, and `AWSCURRENT` still holds the value of the first write. A second `InitGroup` returns nil. | integration (LocalStack) | 2 |
| SG-AC20 | AWS compare-and-swap order: a recording client sees, for one `WriteGroup`, `PutSecretValue` with `VersionStages` `["SAGPENDING"]`, then `UpdateSecretVersionStage` with `MoveToVersionId` equal to the new version and `RemoveFromVersionId` equal to the token. `InvalidParameterException` and `InvalidRequestException` from the second call each give `ErrConflict`. | unit | 2 |
| SG-AC21 | `sag credential create orders --group team` on an `aws-sm` group (LocalStack) stores `orders.conn`, writes `connection: aws-sm:sag/groups/team#orders.conn`, and the item has the tag `sag.group=team` as its only tag. `sag credential delete orders` leaves `{}` and the item exists. | e2e (LocalStack) | 2 |
| SG-AC22 | Daemon AWS path: two resources in one `aws-sm` group open at start with exactly one `GetSecretValue` call, counted by a recording client. Both serve `SELECT 1`. Each extracted value is registered with the scrubber. | unit | 2 |
| SG-AC23 | When the AWS group item is unreachable, both resources of that group are unavailable. A resource of a Podman group and a dedicated `aws-sm` resource in another item are served. When the item becomes reachable, the open retry brings both resources back. | unit | 2 |
| SG-AC24 | e2e on LocalStack: a container from the product image serves `SELECT 1` for two resources in one `aws-sm` group. | e2e (Podman, LocalStack) | 2 |

| SG-AC28 | `sag config check` accepts an `aws-sm` group whose `item` is a full Secrets Manager ARN and whose `writable` is `false`. It rejects the same group with `writable: true` with the exact text `an ARN item requires writable: false`. It rejects an ARN item whose region differs from `storage.aws.region` with the exact text `ARN region <r> differs from storage.aws.region`. A grouped reference `aws-sm:<arn>#<key>` where `<arn>` is the full ARN parses correctly and matches the declared group. | unit | 1 |
| SG-AC29 | `sag config check` with `sag.yaml` that sets both `storage.aws.profile` and `storage.aws.credentials` gives exit 1 and the exact text `storage.aws.profile: cannot be set together with storage.aws.credentials`. | unit: `TestStorageAWSProfileAndCredentialsMutuallyExclusive` | 1 |
| SG-AC30 | `sag config check` with `sag.yaml` that sets `storage.aws.profile` and `storage.aws.region` and no `storage.aws.credentials` gives exit 0. | unit: `TestStorageAWSProfileOnly` | 1 |
| SG-AC31 | `sag config check` with `sag.yaml` that sets `storage.aws.credentials` and `storage.aws.region` and no `storage.aws.profile` gives exit 0. | unit: `TestStorageAWSCredentialsOnly` | 1 |
| SG-AC32 | `sag storage login` with `storage.aws.profile` set and no terminal attached exits 3 with an error message. | unit: `TestStorageLoginProfile_NoTerminal` | 1 |
| SG-AC33 | `sag storage login --static` with `storage.aws.credentials` set and a valid key and secret creates the Podman secret with the label `sag.kind=storage`. | unit: `TestStorageLoginStatic_WritesSecret` | 1 |
| SG-AC34 | When `storage.aws.profile` matches a dependency's AWS profile by `AccountId` and `RoleName` in the cached SSO token, the daemon uses the most recent token from either source. | unit: `TestSelectStorageIdentitySecret_PeerNewerExpiresAt` | 1 |
| SG-AC35 | `sag bootstrap` with `storage.aws.profile` set and no terminal attached and `sag-storage-aws.sso` absent exits 3 with `ErrStorageNoTerminal` message. | unit: `TestBootstrapStorageLoginNoTerminal` | 1 |

- SG-AC7 to SG-AC10, SG-AC17, SG-AC21 and SG-AC24 also run on the Debian test machine with its pinned Podman.

---

## 11. Changes to PRD-devx

- 7.1: add `[--group <group>] [--existing-key <key>]` to the synopsis.
- 8: replace "No source file outside tests contains the string `--showsecret`" with "Exactly one source file outside tests contains the string `--showsecret`: the file of the Podman `ReadGroup` (PRD-groups 4.4)".
- 11.1: add "Exception: `GroupEditor` reads a group value on the host (PRD-groups 4.3)".
- DX-AC33: replace "No non-test source file contains `--showsecret`" with "Exactly one non-test source file contains `--showsecret`, the Podman `ReadGroup` file".

---

## 12. Decisions made in this PRD

| ID | Decision | Assumption |
|---|---|---|
| G-D1 | `GroupStorage` embeds `SecureStorage` and adds three primitives: `ReadGroup`, `WriteGroup`, `InitGroup`. The daemon reads a group with the existing `Load`, and `list` uses the existing `Metadata`. This refines D-sg-6. | The existing operations already cover the daemon read and the metadata read of an item. Fewer primitives give a smaller contract for a later backend. |
| G-D2 | Podman `ReadGroup` uses `podman secret inspect --showsecret`. DX-AC33 changes to allow exactly one non-test file. | Every alternative host read of a Podman secret value needs a container or the storage files of the Podman machine. The read is the price of grouping (D-sg-5). |
| G-D3 | The key check of a grouped create happens inside `AddKey`, after the value input. | A key without a `sag.yaml` entry exists only after an interrupted create or delete. A separate host read before the input adds a second read path for a rare case. |
| G-D4 | `--existing-key` reads no value and runs no connection check. | SAG has no value to check. `sag resource test` proves the reference. |
| G-D5 | The daemon reads one AWS group item at most once per 30 s. | Opens of one start run inside seconds. The open retry interval is 60 s, so a retry always reads again. |
| G-D6 | Layer 1 holds the interface, the Podman backend, the CLI, and the daemon Podman path. Layer 2 holds the AWS backend and the daemon AWS path. | Layer 1 is usable end to end without AWS. Layer 2 builds on a verified layer 1. |
| G-D7 | The backend-neutral add and remove logic is the type `GroupEditor`. | AGENTS.md forbids the vague word Manager in a name. The type edits the keys of one group item. |
| G-D8 | An ARN item in an `aws-sm` group requires `writable: false`. SAG never calls `InitGroup` or `WriteGroup` for it. The region in the ARN must match `storage.aws.region`. | Cross-account write requires a broader tenant resource policy. The read-only constraint is the simpler safe rule. Region enforcement catches a misconfigured ARN before runtime. |
