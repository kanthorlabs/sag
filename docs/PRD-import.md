# SAG Bulk Import: PRD

| Field | Value |
|---|---|
| Owner | Aelita |
| Status | Draft v1 |
| Date | 2026-12-01 |
| Base | `docs/PRD.md` rev 17, `docs/PRD-devx.md` rev 9, `docs/PRD-deps.md` v2, `docs/PRD-groups.md` Draft v1 |

---

## 1. Scope

Today an operator creates one resource with one `sag credential create` call. When dozens of resources exist, the per-call friction is high. `sag import` reads one file that declares many resources and credentials together, validates all entries, confirms once, then applies each in order.

**In scope:**

- A versioned import file format in YAML.
- Credential values supplied by environment variable reference or by a dotenv file. No inline secret value in the import file.
- A dry-run mode that validates all entries and prints a plan without writing anything.
- Per-entry atomicity through rollback (same path as `credential create`).
- Entry ordering: dependencies before the resources that reference them.
- Idempotency: skip an existing resource or dependency by default; `--on-conflict` controls the behavior.
- `sag import` calls the same code path as `credential create` and `credential create --kind aws-ssm`. No second write path exists.
- An `Importer` interface so each resource or dependency kind supplies its own import logic.
- TTY and exit-code rules consistent with existing commands.
- Output that never prints a secret, DSN, token, or host.

**Out of scope:**

- Import of `sag.yaml` server, auth, limits, or storage settings.
- Import of TLS server certificates.
- Update or overwrite of an existing resource (use `credential delete` then `import`).
- Import of agent JWTs.
- Removal of existing resources not present in the import file.
- A remote import from a URL.

---

## 2. Model

An import file is one YAML document. It declares an ordered list of entries. Each entry is one resource or one dependency.

The file holds no secret value. Secret values come from environment variables, resolved at import time from the process environment or from a dotenv file the operator passes with `--env-file`.

---

## 3. Import file schema

### 3.1 Envelope

```yaml
apiVersion: sag/v1
entries:
  - ...
```

| Field | Type | Required | Rule |
|---|---|---|---|
| `apiVersion` | string | yes | Must be `sag/v1`. |
| `entries` | list | yes | Ordered list of entry objects. |

`sag import` rejects an unknown top-level key.

### 3.2 Entry fields common to all kinds

| Field | Type | Required | Rule |
|---|---|---|---|
| `kind` | string | yes | A registered adapter or dependency kind. `postgres`, `aws-ssm`, and future kinds. |
| `name` | string | yes | Matches `^[a-z][a-z0-9-]{0,62}$`. |

Each entry must carry exactly one `kind` and one `name`. All other fields are kind-specific.

### 3.3 PostgreSQL resource entry

```yaml
- kind: postgres
  name: orders
  connection: "${B2B_ORDERS_DSN}"
  agents: [claude-code-shop]
  description: Orders database, schema public.
  tls: verify-full
  tls_ca_path: /path/to/ca.pem
  group: team
  via: [prod-bastion]
  limits:
    max_rows: 500
  redact:
    columns: ["*iban*"]
```

| Field | Type | Required | Rule |
|---|---|---|---|
| `connection` | string | conditional | An env-var reference `${VAR}`, or a bare secret reference `secret:<name>` or `aws-sm:<name>`. Any other value is a usage error at parse time. Required unless `existing_key` is set. Mutually exclusive with `existing_key`. |
| `existing_key` | string | conditional | Key in a read-only group. Required when `group` names a group with `writable: false`. Mutually exclusive with `connection`. |
| `agents` | list of string | yes | JWT `sub` values. At least one. |
| `description` | string | no | At most 500 characters. |
| `tls` | string | no | `verify-full` (default), `insecure-skip-verify`, `disable`. |
| `tls_ca_path` | string | no | Path to PEM CA file on the host. Read at import time. |
| `group` | string | no | Group name from `storage.groups`. Mutually exclusive with a dedicated backend. |
| `via` | list of string | no | At most one dependency name. The named dependency must appear earlier in `entries`. |
| `limits` | object | no | Same keys as `resources.<name>.limits` in `sag.yaml`. |
| `redact` | object | no | Same as `resources.<name>.redact` in `sag.yaml`. |

### 3.4 AWS SSM dependency entry

```yaml
- kind: aws-ssm
  name: prod-bastion
  target: i-0abc123def456
  region: us-east-1
  profile: myprofile
  document: AWS-StartPortForwardingSessionToRemoteHost
```

| Field | Type | Required | Rule |
|---|---|---|---|
| `target` | string | yes | EC2 instance ID. |
| `region` | string | yes | AWS region string. |
| `profile` | string | yes | Named AWS profile in `~/.aws/config`. |
| `document` | string | no | Default: `AWS-StartPortForwardingSessionToRemoteHost`. |

The `aws-ssm` entry carries no credential in the file. `sag import` runs the `sag credential refresh` flow for each `aws-ssm` entry as `credential create --kind aws-ssm` does.

### 3.5 Connection value allowlist

A `connection` value must be exactly one of:

- An env-var reference: matches `^\$\{[A-Z_][A-Z0-9_]*\}$`.
- A Podman secret reference: starts with `secret:`.
- An AWS Secrets Manager reference: starts with `aws-sm:`.

Any other value is a usage error at parse time (exit 2). The error line holds no byte of the connection value. `sag import` expands an env-var reference from the process environment after loading the dotenv file.

### 3.6 Example import file

```yaml
apiVersion: sag/v1
entries:
  - kind: aws-ssm
    name: prod-bastion
    target: i-0abc123def456
    region: us-east-1
    profile: prodprofile

  - kind: postgres
    name: orders
    connection: "${B2B_ORDERS_DSN}"
    agents: [claude-code-shop]
    description: Orders service, primary server.
    via: [prod-bastion]

  - kind: postgres
    name: partner-ledger
    connection: "${PARTNER_LEDGER_DSN}"
    agents: [claude-code-shop]
    tls: insecure-skip-verify
    limits:
      max_rows: 500
    redact:
      columns: ["*iban*"]
```

---

## 4. CLI

### 4.1 Synopsis

```
sag import <file> [--env-file <path>] [--dry-run] [--yes] [--on-conflict skip|fail] [--accept-failed-check]
```

| Flag | Default | Rule |
|---|---|---|
| `--env-file <path>` | absent | Load `KEY=VALUE` pairs from the file before expanding env-var references. Empty lines and lines starting with `#` are skipped. Any other line that does not match `^[A-Za-z_][A-Za-z0-9_]*=` is a usage error (exit 2) with the line number and no value. Values already in the process environment take precedence. |
| `--dry-run` | false | Validate all entries and print a plan. Write nothing. Exit 0 when the plan has no errors, exit 1 when any error exists. |
| `--yes` | false | Skip the interactive confirmation. Removes the terminal requirement. |
| `--on-conflict skip|fail` | `skip` | `skip`: log the conflict and continue. `fail`: exit 1 on the first conflict. |
| `--accept-failed-check` | false | Pass `--accept-failed-check` to each `credential create` call. |

### 4.2 TTY rules

- "A terminal" means the process can open `/dev/tty` (PRD-devx 1.3).
- `sag import` refuses to run when it cannot open `/dev/tty`, unless `--dry-run` or `--yes` is set.
- The confirmation prompt goes to `/dev/tty`. It lists each entry by name and kind. It prints the count of entries to create. It asks the operator to type `yes` to confirm. Any other input stops the command with exit 3.
- `--yes` bypasses the interactive confirmation and removes the terminal requirement. `sag import --yes` on a CI runner is the intended use.
- `--dry-run` also removes the terminal requirement. It prints the validated plan and exits 0 or 1.

### 4.3 Output format

Each output line follows the `<status> <item> <detail>` format of PRD-devx 1.3.

| Status | Line example |
|---|---|
| `ok` | `ok resource orders created` |
| `ok` | `ok dependency prod-bastion created` |
| `skip` | `skip resource orders already exists` |
| `skip` | `skip dependency prod-bastion already exists` |
| `warn` | `warn resource partner-ledger credential check skipped` |
| `fail` | `fail resource orders: <fixed reason>` |
| `fail` | `fail dependency prod-bastion already exists` |

The output never contains the value of an env-var reference, a DSN, a password, or a host from a DSN.

### 4.4 Dry-run output

```
plan: 3 entries (1 dependency, 2 resources)
  create dependency prod-bastion (aws-ssm)
  create resource orders (postgres) via prod-bastion
  create resource partner-ledger (postgres)
env: B2B_ORDERS_DSN [set], PARTNER_LEDGER_DSN [set]
```

Each env-var reference shows the variable name and whether the variable is set in the environment. It never shows the value.

### 4.5 Exit codes

| Code | Meaning |
|---|---|
| 0 | All entries applied (or skipped when `--on-conflict skip`). |
| 1 | At least one entry failed. Entries before the failure that succeeded are not rolled back. |
| 2 | Usage error: bad flag, unknown field, disallowed connection value, missing `kind` or `name`, invalid `--env-file` line. |
| 3 | Refusal: cannot open `/dev/tty` and neither `--dry-run` nor `--yes` given; operator typed something other than `yes`. |

---

## 5. Semantics

### 5.1 Validation pass

Before any write, `sag import` validates all entries:

1. Parse the YAML and check the `apiVersion`.
2. For each entry, validate `kind`, `name`, and all kind-specific fields against the rules of section 3.
3. Check that each `via` list has at most one entry and that the named dependency appears earlier in `entries`.
4. Reject any `connection` value that does not match the allowlist of section 3.5. This is a usage error (exit 2) in both modes.
5. Check that each env-var reference resolves (the variable is set and non-empty). An unresolved reference is a validation error (exit 1 after printing the plan) in both `--dry-run` and normal mode.
6. Check that each `name` is unique within the file.
7. For each env-var reference that resolves: register the expanded value with the scrubber immediately, then verify it meets the kind-specific shape rules. For `postgres`, the DSN must meet the same rules as `credential create` enforces: no query parameters, host present, user present, password present. This step runs in both `--dry-run` and normal mode. The expanded value is not logged.

Validation failures are collected and printed together. `sag import` exits 2 on any validation failure.

### 5.2 Apply pass

After the operator confirms (or `--yes` is set), `sag import` applies each entry in order. Entries that name a `via` dependency always appear after their dependency in the validated order.

For each entry:

1. Check whether the resource or dependency name already exists in `sag.yaml`.
   - `--on-conflict skip`: print `skip resource <name> already exists` or `skip dependency <name> already exists` and continue.
   - `--on-conflict fail`: print `fail resource <name> already exists` or `fail dependency <name> already exists` and exit 1.
2. Call the `Importer` for the entry kind. The `Importer` calls `credential.Create` or `credential.CreateDep` exactly as the CLI does.
3. On success, print `ok resource <name> created` or `ok dependency <name> created`.
4. On failure, print `fail resource <name>: <fixed reason>` or `fail dependency <name>: <fixed reason>` and:
   - If `--on-conflict skip` is set and the failure is not a rollback error, continue to the next entry.
   - Otherwise, exit 1.

The `Importer` is responsible for rollback on its own entry. It calls the same rollback path as `credential.Create`. Entries applied before the failure are not rolled back.

One call to `sag service start` runs after all entries apply. If any entry calls `sag service start` internally (as `credential.Create` does today), that intermediate restart is suppressed. The import command passes a no-op `ServiceStart` to each `Importer` and runs the real restart once at the end.

### 5.3 Atomicity

Each entry is atomic through the rollback of `credential.Create`. The import as a whole is not atomic: a failure on entry N leaves entries 1 to N-1 applied and entries N+1 onwards unapplied. The operator re-runs `sag import` after fixing the cause; entries 1 to N-1 are skipped by `--on-conflict skip` (the default).

### 5.4 Idempotency

A second run of `sag import` with the same file and `--on-conflict skip` (the default) skips each already-existing entry and applies only the new ones.

### 5.5 `sag service start` batching

Each `credential create` call restarts the service. Import suppresses intermediate restarts and runs one restart after the last entry. This reduces total restart count to one.

---

## 6. Internal interface

### 6.1 `Importer`

Package `internal/credential`. Each resource kind and dependency kind implements this interface.

```go
type Importer interface {
    Kind() string
    Import(ctx context.Context, entry ImportEntry, opts ImportCallOptions) error
}
```

| Method | Contract |
|---|---|
| `Kind()` | Returns the kind string, for example `postgres` or `aws-ssm`. |
| `Import` | Applies one entry. Calls `credential.Create` or `credential.CreateDep` with a no-op `ServiceStart`. Returns nil on success. Returns a non-nil error on failure after completing any per-entry rollback. |

### 6.2 `ImportEntry`

```go
type ImportEntry struct {
    Kind        string
    Name        string
    Connection  secret.Credential
    ExistingKey string
    Agents      []string
    Description string
    TLS         core.TLSMode
    TLSCAPem    []byte
    Group       string
    Via         []string
    Limits      *config.Limits
    Redact      *config.Redact

    Target   string
    Region   string
    Profile  string
    Document string

    AcceptFailedCheck bool
}
```

### 6.3 `ImportCallOptions`

```go
type ImportCallOptions struct {
    CfgDir       string
    Backend      secret.SecureStorage
    GroupStorage secret.GroupStorage
    SAGConfig    *config.Config
    OpenTTY      func() (*os.File, error)
    CheckCred    func(ctx context.Context, kind string, tls core.TLSMode, cred secret.Credential, caPem []byte, via string) error
    ContainerRun func(ctx context.Context) (bool, error)
    Out          io.Writer
    Err          io.Writer
}
```

### 6.4 Importer registration

Each kind registers its `Importer` in a compile-time registry alongside its adapter registration. The `postgres` adapter registers a `postgresImporter`. The `aws-ssm` package registers an `ssmImporter`. Future kinds register their own.

---

## 7. Security

- `sag import` refuses any `connection` value that does not match the allowlist of section 3.5. This is a usage error at parse time (exit 2).
- Env-var values are never written to any log, any output line, any audit record, or any error message. The scrubber receives each expanded value at expansion time in the validation pass (step 7 of section 5.1), before the DSN shape check and before any `Importer.Import` call.
- The import file may be committed to source control because it holds no secret value. The operator is responsible for the dotenv file; it must not be committed.
- `sag import` does not disable any SAG read-only control. PROD resources created through `import` are read-only by the same enforcement as any other resource.
- `sag import` does not grant an agent access to a resource that the operator did not list in `agents`. The `agents` field is required.
- `sag import` refuses to run as a command inside the container. It is a host command only, consistent with `credential create`.
- `sag import --yes` on a CI runner is safe only when the CI environment holds the dotenv secrets and the import file holds no inline value.

---

## 8. Acceptance criteria

| ID | Criterion | Environment | Layer |
|---|---|---|---|
| IM-AC1 | `sag import --dry-run` on the example file of section 3.6 prints the plan lines of section 4.4, shows each env-var name as `[set]` or `[unset]`, exits 0 when all variables are set, and exits 1 when any variable is unset. The output holds no env-var value. | unit | 1 |
| IM-AC2 | `sag import` rejects a file without `apiVersion`, with `apiVersion: sag/v2`, and with an unknown top-level key. It exits 2 and prints one error line per violation. | unit | 1 |
| IM-AC3 | `sag import` rejects an entry with a `connection` value that does not match the allowlist of section 3.5 (for example, an inline DSN). It exits 2. The error line holds no byte of the connection value. | unit | 1 |
| IM-AC4 | `sag import` rejects a `via` reference that names an entry appearing later in `entries`, or names an entry absent from `entries`. It exits 2. | unit | 1 |
| IM-AC5 | `sag import` rejects a file with two entries that share a `name`. It exits 2. | unit | 1 |
| IM-AC6 | `sag import` when `/dev/tty` cannot be opened and neither `--dry-run` nor `--yes` is set exits 3. `sag import --dry-run` without `/dev/tty` exits 0 on a valid file. `sag import --yes` without `/dev/tty` exits 0 on a valid file. | unit | 1 |
| IM-AC7 | Interactive confirmation: a fake TTY that sends a string other than `yes` causes exit 3. A fake TTY that sends `yes` causes the apply pass to run. | unit | 1 |
| IM-AC8 | `sag import` with `--on-conflict skip` skips a resource entry whose name already exists in `sag.yaml` and prints `skip resource <name> already exists`. It skips a dependency entry and prints `skip dependency <name> already exists`. It continues and applies the remaining entries. Exit 0 when all non-skipped entries succeed. | unit | 1 |
| IM-AC9 | `sag import` with `--on-conflict fail` exits 1 when any entry name already exists in `sag.yaml`. For a resource it prints `fail resource <name> already exists`; for a dependency it prints `fail dependency <name> already exists`. | unit | 1 |
| IM-AC10 | A `postgres` entry in the import file results in exactly the same `sag.yaml` change, the same Podman secret, and the same `sag credential create` behavior as running `sag credential create` with the equivalent flags. Use a recording backend that captures write calls. | unit | 1 |
| IM-AC11 | An `aws-ssm` entry results in exactly the same `sag.yaml` change and the same Podman secret as `sag credential create --kind aws-ssm` with the equivalent flags. Use a recording backend. | unit | 1 |
| IM-AC12 | `sag import` calls `sag service start` exactly once after all entries apply, regardless of the number of entries. A recording `ServiceStart` counter asserts a count of 1. | unit | 1 |
| IM-AC13 | An `--env-file` dotenv file is loaded before env-var expansion. A variable in `--env-file` is used when the variable is absent from the process environment. A variable in the process environment takes precedence over `--env-file`. | unit | 1 |
| IM-AC14 | A failure on entry N (a recording `Importer` that returns an error) leaves entries 1 to N-1 applied and exits 1. Entries N+1 onwards are not attempted. `sag service start` is not called. | unit | 1 |
| IM-AC15 | `sag import` output holds no byte of any expanded env-var value, any DSN, any password, or any host extracted from a DSN. A recording scrubber asserts registration of each expanded env-var value at expansion time in the validation pass, before the DSN shape check and before any `Importer.Import` call. | unit | 1 |
| IM-AC16 | End-to-end: `sag import --yes` with the example file of section 3.6 (env vars set, no `aws-ssm` entry, Podman backend) creates both PostgreSQL resources. `SELECT 1` through the MCP tool returns `1` for each. | e2e (Podman) | 2 |
| IM-AC17 | End-to-end with `--on-conflict skip`: run `sag import --yes` twice with the same file. The second run prints two `skip` lines and exits 0. The resources serve correctly. | e2e (Podman) | 2 |

---

## 9. Changes to other PRDs

### 9.1 PRD-devx section 1.1

Add `sag import` to the host command table:

| Host command | Description |
|---|---|
| `sag import <file> [--env-file <path>] [--dry-run] [--yes] [--on-conflict skip\|fail] [--accept-failed-check]` | Import many resources and dependencies from one file. |

This entry is added to `docs/PRD-devx.md` section 1.1 in the worktree.

---

## 10. Decisions

| ID | Decision | Constraint |
|---|---|---|
| IM-D1 | The import file format is YAML with a top-level `apiVersion: sag/v1` and an `entries` list. Each entry carries a `kind` field. | The project already uses `go.yaml.in/yaml/v3`. A single envelope with a `kind` per entry lets future kinds plug in without changing the envelope. `apiVersion` enables a non-breaking format upgrade later. |
| IM-D2 | Credential values enter only as env-var references (`${VAR}`) or as existing backend references (`secret:`, `aws-sm:`). Inline DSN text is rejected. A dotenv file reference is `--env-file <path>` on the command line, not a field in the import file. | An import file with no secret value is safe to commit. The dotenv file stays outside version control. `${VAR}` is the common convention; it matches the shell idiom that operators already use for `.env` files. |
| IM-D3 | Validation runs for all entries before any write. The confirmation prompt follows validation. `sag import` exits 2 on any validation error without prompting. | Catching all errors before writing avoids partial apply from a typo caught late. The existing `sag config check` follows the same collect-all-and-report pattern. |
| IM-D4 | Atomicity is per-entry. The import as a whole is not atomic. A second run with `--on-conflict skip` (the default) is the recovery path. | Per-entry atomicity reuses the rollback of `credential.Create` with no new mechanism. Full-file atomicity would require a new two-phase commit that conflicts with the existing sequential write model (sag.yaml is a text file with no transaction support). |
| IM-D5 | `sag import` calls `credential.Create` and `credential.CreateDep` through the `Importer` interface. No second write path exists. | AGENTS.md requires one responsibility per component. A second write path would duplicate the rollback, the secret naming, and the config update logic. |
| IM-D6 | `sag import` suppresses intermediate `sag service start` calls and runs one restart after the last entry. | Each restart is a container recreate. N restarts for N entries waste time and cause N short outage windows. One restart has the same end state. |
| IM-D7 | The per-kind importer interface is named `Importer` with one method `Import`. Each kind registers its `Importer` at compile time alongside its adapter. | AGENTS.md forbids vague words (Handler, Manager). `Importer` names the one responsibility. Compile-time registration matches the existing adapter registration pattern. |
| IM-D8 | `--on-conflict skip` is the default. `--on-conflict fail` is opt-in. | Idempotent re-runs are the safer default for an import tool. `fail` is available for CI pipelines that require exact state. |
| IM-D9 | Each expanded env-var value is registered with the scrubber at expansion time in the validation pass, before the DSN shape check and before any `Importer.Import` call. | The scrubber rule of PRD 10.2 applies to import output. Early registration closes the window between expansion and the first use of the value where it could appear in an error or a log. |
| IM-D10 | `sag import` is a host command. It is not available inside the container. | `credential create` is a host command. Import calls the same code. Making it a container command would require secret resolution inside the container, which contradicts the existing model. |

---

## 11. Open questions

| ID | Question | Recommendation |
|---|---|---|
| Q1 | Should `sag import` support grouped resources through `--group` on individual entries, or require a top-level `default_group` override? | Support `group` per entry (as modeled in section 3.3). An operator can target different groups for different resources in one file. A top-level default would add complexity for little gain. |
| Q2 | When a `postgres` env-var value expands to a valid DSN but the credential check fails (network unreachable), should the import stop or continue with `--accept-failed-check`? | Stop by default. `--accept-failed-check` already passes through to each `credential create` call and covers this case. |
| Q3 | Should `--on-conflict update` be supported (delete the existing resource and re-create with the new value)? | Not in this version. Update is destructive and hard to roll back across N entries. Use `credential delete` then `import`. |
| Q4 | Should the dotenv file format support multi-line values and quoted strings, or only simple `KEY=VALUE` lines? | Simple `KEY=VALUE` lines with `#` comments only. The common `.env` convention for DSN values puts the full DSN on one line. A POSIX-compliant dotenv parser is not needed. |
| Q5 | Should `sag import` accept the import file from standard input (`-`) in addition to a path argument? | Yes, to support pipeline use (`cat import.yaml | sag import - --yes`). After B1, `--yes` removes the terminal requirement, so reading the file from stdin is unblocked. `--yes` is required when `-` is used. Ulrich must confirm inclusion in this version. |
