# SAG Dependency Lifecycle: PRD addendum

| Field | Value |
|---|---|
| Owner | Ulrich |
| Status | Revision 1 |
| Date | 2026-11-30 |
| Base | `main` `ea61560` |
| Addendum to | `docs/PRD-deps.md`, `docs/PRD-cloud-login.md` |

---

## 1. Scope

SAG manages the full lifetime of the credentials of each `aws-ssm` dependency. The daemon tracks each deadline, renews before it, reconnects, and keeps the newest token document across a restart. MCP tools are the main trigger of SAG actions. The host hooks are a secondary trigger. The interactive login stays with the official `aws` CLI on the host.

**In scope:**

- Dependency states and deadlines in the daemon.
- Renewal before a deadline.
- An encrypted token store on the state volume.
- Token selection and renewal at daemon start.
- The reload socket operations `status` and `refresh`, and the internal command `sag dep status --json`.
- The MCP tools `dependency_status` and `dependency_refresh`.
- `sag dependency refresh --expired` asks the daemon before a login.
- A Claude Code `PreToolUse` hook for SAG tools.

**Out of scope:**

- A login from the container. The container never runs a browser flow and never registers an OIDC client.
- A pi tool-call hook.
- Kinds other than `aws-ssm`.
- A change of the query error text of PRD-deps 6.4.

**Sections superseded in the base documents:**

| Addendum section | Supersedes |
|---|---|
| 3 | PRD-deps 6.3: "Stores the new access token ... in memory only". The daemon also writes it to the token store. |
| 3 | PRD-deps R-dep-5. A restart keeps the newest renewal. |
| 3, 4 | PRD-deps 10: "SAG never writes ... from inside the container" stays for `~/.aws`. The token store is on the state volume. |
| 6.1 | PRD-cloud-login 4.3 "Token check". |
| 6.3 | PRD-deps 6.2 step 3 and PRD-cloud-login 4.3 "Token check": a usable token needs no login. |
| 6.4 | PRD-cloud-login 4.5 "Daemon handler": a reload also ends on `login_required` or after 60 seconds. |
| 6.2 | PRD-cloud-login 5.2 adds a second hook entry. |
| 1 | PRD-cloud-login 1: the session-start hook is a secondary trigger. |

## 2. Lifecycle

### 2.1 States

| State | Meaning |
|---|---|
| `starting` | `Start` runs. |
| `ready` | `Start` passed. Health checks run. |
| `reconnecting` | `Start` or a health check failed with an error that is not a session end. Backoff of PRD-deps applies. |
| `login_required` | Renewal is impossible: the SSO session ended, the refresh token is absent or rejected, or the client registration expired. |
| `stopped` | The supervisor stopped the dependency. |

- An `ErrSSOExpired` from `Start`, a health check or a renewal moves the dependency to `login_required`.
- In `login_required` the lifecycle does not retry. It waits for a reload (PRD-cloud-login 4.5) or a `refresh` operation (section 4.3).
- A reload in `login_required` starts the lifecycle again. The existing reload rules of PRD-cloud-login 4.5 apply.
- Each state change writes one daemon log line with `dep_event` set to the new state.

### 2.2 Deadlines

Each `aws-ssm` dependency reports these deadlines. Each value is an RFC 3339 UTC time, or empty when unknown.

| Field | Source |
|---|---|
| `access_token_expires_at` | `expiresAt` of the token document, or the time from `expiresIn` after a renewal. |
| `role_credentials_expires_at` | `Expiration` of the last `GetRoleCredentials` result. |
| `client_registration_expires_at` | `registrationExpiresAt` of the token document. |

### 2.3 Renewal before a deadline

- The daemon renews 10 minutes before the earlier of `access_token_expires_at` and `role_credentials_expires_at`.
- A renewal calls `CreateToken` with the refresh token when the access token expires within 10 minutes. Then it calls `GetRoleCredentials` when the role credentials expire within 10 minutes.
- A renewal that gives `ErrSSOExpired` moves the dependency to `login_required`.
- A renewal that moves the dependency to `login_required` cancels a start in progress. A start that fails because its context is cancelled changes no state and writes no log line. The dependency stays `login_required`.
- A renewal that fails with another error keeps the state and tries again after 60 seconds.
- `CreateToken` gives `ErrSSOExpired` only for an authorization error (`isAuthError`). A transport error or a server error gives a plain error. The current code returns `ErrSSOExpired` for each `CreateToken` error and must change.
- The renewal of PRD-deps 6.3 in `DialContext` stays.
- One mutex for each dependency serializes the timer renewal, a reload, a `refresh` operation and the token store write. `ReplaceSecret` sets each deadline from the new document and clears the role credentials.

## 3. Token store

- Path: `/var/lib/sag/deps/<dep>.sso.enc`. Directory mode 0700. File mode 0600. Owner uid 65532.
- Content: the token document of PRD-deps 6.1, encrypted with AES-256-GCM. The file holds a 12-byte random nonce, then the ciphertext. The additional data is the dependency name.
- Key: HKDF-SHA256 over `sag-master-key` with the info string `sag/dep-token/v1`, 32 bytes.
- A new `sag-master-key` makes each store file undecryptable. Selection then uses the Podman secret (section 3.1 step 2).
- Write: to a temporary file in the same directory, then rename.
- The daemon writes the store after each successful `CreateToken` renewal and after each accepted reload.
- The daemon registers each token value with the scrubber before it writes the store.

### 3.1 Selection at start

1. Read the Podman secret `sag-dep-<dep>.sso`.
2. Read and decrypt the store file. When the file is absent, cannot be decrypted, or cannot be parsed: use the Podman secret. A failure to decrypt or parse writes the log line `dependency store ignored` with `dep_name`.
3. When the identity of the store document (account id, role name, region, start URL) differs from the Podman secret: use the Podman secret.
4. When the store `expiresAt` is later than the Podman secret `expiresAt`: use the store document. Otherwise use the Podman secret.
5. `Start` renews at once when the selected access token expires within 10 minutes and a refresh token and a valid client registration exist.

### 3.2 Cleanup

At start, the daemon deletes each store file whose dependency name is not in `sag.yaml`.

## 4. Status and refresh

### 4.1 Status entry

```json
{
  "name": "eu-bastion",
  "kind": "aws-ssm",
  "state": "ready",
  "access_token_expires_at": "2026-11-30T10:00:00Z",
  "role_credentials_expires_at": "2026-11-30T09:15:00Z",
  "client_registration_expires_at": "2027-02-27T08:00:00Z",
  "last_error": "",
  "login_command": ""
}
```

- `last_error` is one of these codes, or empty: `session_ended`, `renewal_failed`, `ssm_access_denied`, `ssm_target_unreachable`, `start_failed`. The entry never holds the error text, because the texts of PRD-deps 5.6 name the target and the host.
- `login_command` is `sag dependency refresh --expired` in `login_required`, otherwise empty.
- The entry never holds a token, a key, an account id, a role name, a target, a host or a start URL.

### 4.2 Socket operation `status`

- Request: `{"op":"status"}`.
- Response: `{"ok":true,"dependencies":[<entry>...]}`, sorted by name.
- A request without `op` is a reload request of PRD-cloud-login 4.5.

### 4.3 Socket operation `refresh`

- Request: `{"op":"refresh","dep":"<dep>"}`.
- Unknown dependency: `{"ok":false,"error":"dependency <dep>: not found"}`.
- When the last forced renewal of the dependency is less than 60 seconds old: no renewal. The response is `{"ok":true,"dependency":<entry>}`.
- In `ready`, `starting` or `reconnecting`: force a renewal of the access token and the role credentials, then start the lifecycle again when the state is not `ready`.
- In `login_required`: run `Start` one time. A pass starts the lifecycle.
- The response waits until the state is `ready` or `login_required`, at most 30 seconds. The supervisor signals each state change to the waiters, not only `ready`. After 30 seconds the response holds the current state. Then it is `{"ok":true,"dependency":<entry>}`.

### 4.4 `sag dep status --json` (internal)

- Kind: internal. On the host it exits 2, as `sag dep reload`.
- In the container it sends the `status` operation and prints the response on one line. Exit 0 on `ok`, exit 1 otherwise.

## 5. MCP tools

The daemon registers `dependency_status` and `dependency_refresh` only when `sag.yaml` declares at least one dependency. Without a dependency, `tools/list` holds only the tools of PRD.md section 13.3 (AC30). A new dependency in `sag.yaml` takes effect at the next daemon start.

### 5.1 Visibility

An agent sees a dependency when the dependency is in `via` of a resource that `list_resources` shows to the agent. A hidden dependency and an unknown dependency give the same error.

### 5.2 `dependency_status`

- Arguments: an empty JSON object.
- Result: `{"dependencies":[<entry>...]}` with the visible dependencies.
- Annotations: read-only.
- Audit: one record with operation `dependency_status`.

### 5.3 `dependency_refresh`

- Arguments: `{"name":"<dep>"}`.
- Behavior: the `refresh` operation of section 4.3.
- Result: `{"dependency":<entry>}`.
- Hidden or unknown name: error code `not_found`, message `dependency <name>: not found`.
- Annotations: not read-only, idempotent, not destructive.
- Audit: one record with operation `dependency_refresh` and the dependency name.

### 5.4 Descriptions

The tool descriptions tell the agent: "When state is login_required, show login_command to the user. The user runs it on the host. Then call dependency_refresh."

## 6. Host

### 6.1 `sag dependency refresh --expired`

When the container `sag` runs:

1. Run `podman exec -i sag sag dep status --json` with a 10-second timeout.
2. A profile needs work when one of its dependencies has state `login_required`.
3. For each such profile: when the AWS CLI cache token is usable (section 6.3), write the Podman secret and send the reload of PRD-cloud-login 4.5.
4. When the token is not usable, or a reload of step 3 answers `login_required` (section 6.4): run the login command of PRD-cloud-login 4.3 one time. Then write the Podman secret and send the reload again.
5. When a reload after the login answers `login_required`: exit 1 with `dependency <dep>: login_required`.
6. When no profile needs work: print nothing and exit 0.

When the container does not run, or the status call fails: a profile with a usable cache token needs no login. Otherwise the login of PRD-cloud-login 4.3 applies.

`sag dependency refresh <dep>` and `sag dependency create --kind aws-ssm` follow steps 3 to 5 for their dependency.

**New dependency lifecycle rule.** When `sag dependency create --kind aws-ssm` creates a new dependency and the container `sag` is running, it restarts the service after writing the Podman secret. A reload is not used for a new dependency because the daemon does not know the dependency and because the secret mount requires a container restart. When the container is not running, the service start is skipped; the daemon picks up the new dependency and its secret at the next start.

### 6.2 Claude Code `PreToolUse` hook

With the `--login-hook` answer `yes`, agent setup also adds this entry to `hooks.PreToolUse` in `<dir>/settings.json`:

```json
{
  "matcher": "mcp__sag__.*",
  "hooks": [
    {
      "type": "command",
      "command": "sag dependency refresh --expired --quiet",
      "timeout": 300
    }
  ]
}
```

- The marker, the second-run rule and the removal rule of PRD-cloud-login 5.2 apply. Agent setup identifies the entry by the matcher and the command string.
- Agent setup checks the `SessionStart` entry and the `PreToolUse` entry one by one. An install that has only the `SessionStart` entry and the answer `yes` gets the `PreToolUse` entry. `ok login-hook claude-code` prints only when both entries are present.
- Shape assumption: Claude Code 2.1.332 reads `hooks.PreToolUse` as a list of matcher objects. `matcher` is a regular expression on the tool name. An MCP tool name is `mcp__<server>__<tool>`. Exit 2 blocks the tool call. Exit 1 and exit 3 do not block it. LC-AC16 verifies this.
- With `--quiet`, `sag dependency refresh --expired` exits 0, 1 or 3, never 2. Claude Code blocks the tool call on exit 2.

### 6.3 Usable token

An AWS CLI cache token is usable when one of these is true:

- The access token is valid for 5 minutes or more.
- The token has a refresh token, a client id and a client secret, and its `registrationExpiresAt` is in the future.

The daemon renews a usable token with an expired access token (section 2.3). The host never calls AWS for a renewal.

### 6.4 Reload answer

- The daemon answers a reload when the dependency reaches `ready`: `{"ok":true}`.
- When the dependency reaches `login_required`: `{"ok":false,"error":"login_required"}`. `sag dep reload` prints `sag: reload failed: login_required` and exits 1.
- When neither state comes within 60 seconds: `{"ok":false,"error":"context deadline exceeded"}`. The lifecycle continues.

### 6.5 Shared SSO identity at open

**Identity.** Two `aws-ssm` dependencies share an identity when their SSO start URL, SSO region, AWS account ID, and role name are all equal.

**Rule.** When the daemon opens dependency configs at start, it gives each dependency the newest unexpired token among all tokens of its identity. The candidates are the Podman secret and the token store file of every dependency that shares the identity, including the dependency itself. When a candidate has an identity that differs on any identity field, it is not used. This rule is applied independently per dependency.

**Scrubber.** Every token value given to a dependency is registered with the scrubber, regardless of whether it came from that dependency's own secret or from a peer.

## 7. Security

- The token store is encrypted with a key that only the daemon can derive. The state volume is not readable from the host without the master key.
- The status entry has no secret value (section 4.1).
- An agent can trigger a renewal but cannot trigger a login. A login needs the host command and a browser approval.
- The 60-second limit of section 4.3 bounds the AWS calls that an agent can cause.
- Residual risk: the AWS documentation does not state whether a refresh makes the earlier refresh token stop working. Plan task T0 checks it before the implementation.

## 8. Acceptance criteria

| ID | Criterion | Kind | Phase |
|---|---|---|---|
| LC-AC1 | A renewal error `ErrSSOExpired` from `Start`, a health check or a timer renewal moves the dependency to `login_required`. In `login_required`, `Start` is not called again within 3 minutes without a reload or a `refresh` operation. | unit | B |
| LC-AC2 | With a fake SSO OIDC server and an access token that expires in 11 minutes, the daemon calls `CreateToken` within 2 minutes, without a query. | unit | B |
| LC-AC3 | After a successful renewal, `/var/lib/sag/deps/<dep>.sso.enc` exists with mode 0600. It does not contain the access token or the refresh token as plain text. Decryption with the derived key gives the renewed token document. Decryption with another dependency name as additional data fails. | unit | B |
| LC-AC4 | Selection at start: (a) a store document with a later `expiresAt` and the same identity is used; (b) a store document with an earlier `expiresAt` is not used; (c) a store document with another identity is not used; (d) a corrupt store file is ignored and the log line `dependency store ignored` is written. | unit | B |
| LC-AC5 | At start, a store file of a dependency that `sag.yaml` does not name is deleted. | unit | B |
| LC-AC6 | The socket operation `status` returns one entry for each dependency, sorted by name, with the fields of section 4.1. A test secret with known token, account id, target and start URL values: none of these values is in the response. | unit | B |
| LC-AC7 | The socket operation `refresh` forces a renewal: the fake OIDC server counts one `CreateToken` call. A second call within 60 seconds causes no further `CreateToken` call and returns the entry. An unknown dependency gives `dependency <dep>: not found`. | unit | B |
| LC-AC8 | A request without `op` is handled as a reload. The reload tests of PRD-cloud-login pass without change. | unit | B |
| LC-AC9 | `sag dep status --json` on the host exits 2. | unit | B |
| LC-AC10 | MCP `dependency_status`: an agent sees only the dependencies in `via` of its visible resources. An agent without such a resource gets an empty list. | e2e | B |
| LC-AC11 | MCP `dependency_refresh`: a hidden dependency and an unknown dependency give the same error code and message. A visible dependency in `login_required` returns `login_command` `sag dependency refresh --expired`. Each call writes one audit record with the operation name. | e2e | B |
| LC-AC12 | `sag dependency refresh --expired` with a fake daemon status: (a) all `ready`: no login, no output, exit 0; (b) one `login_required` and a cache token valid for 2 hours: no login, a reload is sent; (c) one `login_required` and an expired cache token: one login, then a reload. | unit | B |
| LC-AC13 | `sag agent setup claude-code --login-hook yes` adds the `PreToolUse` entry of section 6.2 in addition to the `SessionStart` entry. A second run leaves the file unchanged. `--login-hook no` adds neither entry. | devx | A |
| LC-AC14 | `sag dependency refresh --expired --quiet` never exits 2: with a status call that fails and a login that fails, the exit code is 3 or 1. | unit | B |
| LC-AC17 | A health check that gives `ErrSSOExpired` moves the dependency to `login_required`. `Start` is not called again within 3 minutes. | unit | B |
| LC-AC18 | A timer renewal whose `CreateToken` call gets a transport error leaves the state `ready`, writes one log line, and calls `CreateToken` again after 60 seconds. | unit | B |
| LC-AC19 | A `refresh` operation on a dependency whose `Start` gives `ErrSSOExpired` returns `{"ok":true}` with state `login_required` within 30 seconds, not an error. | unit | B |
| LC-AC20 | `last_error` holds only a code of section 4.1. With an SSM access-denied failure on a known target, the entry does not contain the target. | unit | B |
| LC-AC15 | Restart: the daemon renews (fake OIDC), stops, and starts again with the original Podman secret. The Podman secret holds an expired access token. The second start uses the renewed token from the store: the fake SSO OIDC server gets no `CreateToken` call after the restart, and `SELECT 1` through the dependency returns `1`. | e2e | B |
| LC-AC16 | Real harness, phase A, Claude Code 2.1.332: after `agent setup claude-code --login-hook yes`, a stub `sag` on `PATH` writes a marker file on `dependency refresh --expired --quiet` and exits 3. A `claude -p` session calls the SAG tool `list_resources`. The marker file exists, and the tool call returns a result. | devx | A |
| LC-AC21 | An install with only the `SessionStart` entry: `agent setup claude-code --login-hook yes` adds the `PreToolUse` entry and keeps the `SessionStart` entry once. | devx | A |
| LC-AC22 | Usable token rule of section 6.3: a token valid for 59 minutes is usable. An expired access token with a refresh token and a live registration is usable. An expired access token without a refresh token, without a client id or secret, or with an expired registration is not usable. `dependency refresh --expired` without a daemon and `dependency refresh <dep>` run no login for a usable token. | unit | B |
| LC-AC23 | Reload answer of section 6.4: a reload whose `Start` gives `ErrSSOExpired` answers `login_required` within 5 seconds. A reload whose `Start` never succeeds answers at the time limit. | unit | B |
| LC-AC24 | Login fallback: a usable cache token and a reload that answers `login_required` give one login and a second reload. A second `login_required` answer gives exit 1 and no second login. A token that is not usable gives one login before the first reload and no login after it. | unit | B |
| LC-AC25 | Cancelled start: a start that blocks until its context ends, then a move to `login_required` and a cancel, leaves the state `login_required`. The log has no `dependency start failed` line. |
| LC-AC26 | `sag dependency create --kind aws-ssm` with the container running: the service is restarted. With the container stopped: the service is not started. | unit | - |
| LC-AC27 | Shared SSO identity: two aws-ssm dependencies with the same identity and different token ages. `DependencyOpenConfig` gives each dependency the newest token. A token of a dependency with a different account id is not used. | unit | - |
