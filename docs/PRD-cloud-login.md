# SAG Cloud Login: PRD addendum

| Field | Value |
|---|---|
| Owner | Ulrich |
| Status | Revision 1 |
| Date | 2026-11-29 |
| Base | `main` `68997ef` |
| Addendum to | `docs/PRD-deps.md`, `docs/PRD-devx.md` |
| Decisions | D-cl-1 .. D-cl-12 (`cloud-login-decisions.md`) |

---

## 1. Scope

This document specifies the cloud SSO login registration and automatic refresh for SAG.

**In scope:**

- A top-level `logins` map in `sag.yaml` that holds a custom login command per `<provider>/<profile>`.
- `sag dependency login` to register or remove a login command.
- `sag dependency refresh --expired` to refresh all expired SSO tokens in one call.
- `--quiet` flag for use in a session-start hook with no stdout output.
- `sag dep reload` as a new internal container command that updates the in-memory token without a daemon restart.
- `sag agent setup --login-hook yes|no` that installs the hook in Claude Code and pi.
- Bootstrap detection of cloud CLIs and SSO profiles with next-step suggestions.
- AWS SSO only. Azure and GCP are detected and reported as unsupported.

**Out of scope:**

- Azure (`az`) and GCP (`gcloud`) login automation.
- Writing to `~/.aws` from the host or the container.
- Shared credentials or environment-variable credentials.
- Multiple cloud accounts per profile.
- Login command validation at registration time.

**Sections superseded in addendum base documents:**

| Addendum section | Supersedes |
|---|---|
| 4.2 | PRD-deps 6.2 steps 3 and 6 (exit 3 rule and restart step) |
| 4.2 | PRD-deps 7.1 step 5 (the create flow restart reference; dep reload replaces restart when the daemon runs) |
| 9 (CL-AC6, CL-AC7) | PRD-deps DP-AC27: new text: the login command runs with stdin from `/dev/null`; exit 3 fires only when the login command exits non-zero and no terminal is available |

---

## 2. `sag.yaml` schema

### 2.1 Top-level `logins` map

```yaml
logins:
  aws/myprofile:
    command: [aws, sso, login, --profile, myprofile]
  aws/work:
    command: [granted, sso, login, --profile, work]
```

The key format is `<provider>/<profile>`. Supported providers in this version: `aws`. An entry is optional. When no entry exists for a profile, the default command applies: `[aws, sso, login, --profile, <profile>]`.

Field rules:

| Field | Type | Rule |
|---|---|---|
| `logins` | map | Optional. When present, must be a YAML mapping. |
| `logins.<key>` | string | Key format `<provider>/<profile>`. Provider must be `aws`. |
| `logins.<key>.command` | list of strings | Required. At least one element. First element must not be empty. |

### 2.2 `sag config check` additions

`sag config check` applies these rules and prints one error line per violation.

| Rule | Error text |
|---|---|
| `logins` is not a mapping | `logins: must be a map` |
| `logins.<key>` has no `/` | `login <key>: key must be <provider>/<profile>` |
| `logins.<key>` provider is not `aws` | `login <key>: unknown provider <provider>` |
| `logins.<key>.command` is absent or empty | `login <key>: command is required` |
| `logins.<key>.command` is not a list | `login <key>: command must be a list` |
| `logins.<key>.command[0]` is empty | `login <key>: command[0] must not be empty` |
| `logins.<key>` has an unknown field | `login <key>: unknown field <field>` |

---

## 3. Bootstrap detection

Bootstrap reads `~/.aws/config` on the host (read only, D-cl-12). It scans for SSO profiles.

An SSO profile has `sso_start_url` or a `sso_session` reference with a matching `[sso-session ...]` stanza.

**Next-step suggestions** printed after the existing bootstrap steps:

For each SSO profile named `<profile>` found in `~/.aws/config`:

```
info aws profile <profile> found; to create a dependency:
info   sag dependency create <dep> --kind aws-ssm --profile <profile> --target <id> --region <region>
info   sag agent setup claude-code --login-hook yes
```

The `<dep>`, `<id>`, and `<region>` values are placeholders. Bootstrap does not resolve them.

For each of `az` and `gcloud` present in `PATH`:

```
info <provider> cli found; not supported in this version
```

Bootstrap does not fail or exit non-zero because of these lines.

---

## 4. Commands

### 4.1 `sag dependency login <provider>/<profile> -- <argv>...`

Registers or replaces a `logins` entry.

```
sag dependency login aws/<profile> -- <argv>...
```

Steps:

1. Take the host lock `<cfg>/lock`.
2. Load `sag.yaml`. Create `logins` if absent.
3. Set `logins.aws/<profile>.command` to `<argv>`.
4. Write `sag.yaml` with the JSON write rule (atomic rename, existing mode kept, new mode 0600).
5. Run `sag config check`. On failure: restore the previous `sag.yaml` and exit 1.
6. Print `ok login aws/<profile>`.

Exit 0 on success. Exit 1 on failure. Exit 2 on a usage error.

The separator `--` is required. A missing `<argv>` after `--` gives exit 2 and the usage line:

```
usage: sag dependency login aws/<profile> -- <argv>...
```

### 4.2 `sag dependency login <provider>/<profile> --default`

Removes a `logins` entry and restores the default command.

```
sag dependency login aws/<profile> --default
```

Steps:

1. Take the host lock `<cfg>/lock`.
2. Load `sag.yaml`.
3. Delete `logins.aws/<profile>`. When the key is absent, treat as success.
4. Write `sag.yaml`.
5. Print `ok login aws/<profile> default`.

Exit 0 on success. Exit 1 on failure.

### 4.3 `sag dependency refresh --expired [--quiet] [--detach]`

Refreshes the Podman secret of each dependency whose SSO token is absent, expired, or expires within 1 hour.

```
sag dependency refresh --expired [--quiet] [--detach]
```

The existing `sag dependency refresh <dep>` behavior is unchanged.

**`--detach` flag:** Requires `--expired`. The parent process starts a detached child with `setsid`, passes `--expired --quiet` to it, and exits 0 immediately. The child writes its log to `<cfg>/logs/credential-refresh.log`. The parent never waits for the child. This flag is for use in the `SessionStart` hook only.

**Lock:**
- Without `--quiet`: lock acquisition is unbounded. The call waits until the lock is free.
- With `--quiet`: lock acquisition is bounded by the same 120-second deadline as the login command. When the deadline expires, the call exits 3 with `refuse lock: run sag dependency refresh --expired on a terminal`.
- `refresh --expired` holds the lock for the full operation after acquisition, the same as `refresh <dep>`.

**Login deadline:** Each login command runs with a 120-second deadline. When the deadline expires or the parent context is canceled (by SIGINT or SIGTERM), the command is killed and the call exits 3 with `refuse login aws/<profile>: command exited <code>; run sag dependency refresh --expired on a terminal`.

**Profile grouping (D-cl-5):** Group all `aws-ssm` dependencies by their `profile` field. For each profile, run the login command one time. Update all dependencies that share that profile.

**Login command selection (D-cl-3):** Use `logins.aws/<profile>.command` when present. Use `[aws, sso, login, --profile, <profile>]` otherwise.

**Token check:** A token is due for refresh when:
- The file `~/.aws/sso/cache/*.json` for the profile is absent or unreadable.
- The `expiresAt` field is absent or its value is in the past or within 60 minutes of now.

**Login execution (D-cl-6):** When a profile needs refresh:

1. Start the login command. Set standard input to `/dev/null`. Direct standard error to the host standard error. Direct standard output:
   - Without `--quiet`: to the host standard output.
   - With `--quiet`: to the host standard error.
2. When the command exits 0: re-read the cached token files. For each dependency on that profile: build the SSO secret JSON, write or replace the Podman secret, and send it to the running daemon with `podman exec -i sag sag dep reload <dep>` (section 4.4). When the daemon does not run, skip the reload step. Print `ok dependency <dep> secret sag-dep-<dep>.sso`.
3. When the command exits non-zero and a terminal is available (`/dev/tty` opens): print `fail login aws/<profile>: command exited <code>` and exit 1.
4. When the command exits non-zero and no terminal is available, or when the login deadline fires: exit 3 with the message `refuse login aws/<profile>: command exited <code>; run sag dependency refresh --expired on a terminal`.

**`--quiet` behavior:**
- No stdout output in any case.
- All errors go to stderr.
- Exit 0 when no refresh was needed or when all refreshes and reloads succeeded.
- Exit 3 as described in step 4 and in the lock-wait rule.
- Exit 1 on other errors.

When no dependency needs a refresh, print nothing and exit 0.

**Update of PRD-deps 6.2 step 3:** The exit 3 rule fires only when the login command exits non-zero and no terminal is available. The command always starts with stdin from `/dev/null`. The pre-emptive exit 3 of PRD-deps 6.2 (failing when `/dev/tty` cannot be opened before trying) does not apply.

**Update of PRD-deps 6.2 step 6:** When the daemon runs, replace the Podman secret and send `dep reload` as above. When the daemon does not run, replace the Podman secret only; the daemon reads it at next start.

### 4.4 `sag dependency delete <dep>` logins cleanup

When `dependency delete <dep>` removes a dependency and no other remaining dependency uses `dep.profile`, it also deletes `logins.aws/<dep.profile>` from `sag.yaml`. When another dependency still uses that profile, the entry stays. When no `logins.aws/<dep.profile>` entry exists, the step is a no-op.

### 4.5 `sag dep reload <dep>` (internal)

Reloads the in-memory SSO secret of a running dependency without a daemon restart.

This command is `kindInternal`. On the host it gives exit 2.

```
sag dep reload <dep>
```

Standard input: the JSON secret document (the same format as the Podman secret `sag-dep-<dep>.sso`).

**Channel:** The `sag serve` process listens on a Unix domain socket at `/var/lib/sag/reload.sock`. Owner: uid 65532. Mode: 0600. At daemon start, the daemon unlinks any stale `/var/lib/sag/reload.sock` file before calling `net.Listen`. `sag dep reload` connects to this socket with a 10-second timeout, writes the reload request, and waits for the response.

**Wire format (line-delimited JSON):**

Request: `{"dep":"<name>","secret":"<base64-encoded JSON>"}` followed by newline.

Response: `{"ok":true}` or `{"ok":false,"error":"<text>"}` followed by newline.

**Authentication:** Filesystem ownership. Only processes running as uid 65532 inside the container can connect to a socket owned by uid 65532 with mode 0600. No other authentication is required.

**Reload validation:** Before updating any state, the daemon checks that the `accountId`, `roleName`, `region`, and `startUrl` fields of the reload secret match the values in the currently loaded secret. A mismatch gives `{"ok":false,"error":"dependency <dep>: secret identity mismatch"}` and no state change. A changed identity requires `sag dependency create` and a full restart.

**Daemon handler (D-cl-7):** On receiving a reload request:

1. Decode the secret JSON.
2. Validate identity fields against the loaded secret (see above).
3. Register the new token values with the scrubber.
4. Acquire the dep entry lock. Cancel the running `Start` goroutine (via context cancel) and wait for it to return before proceeding. The supervisor must not run `Stop` and `Start` concurrently on the same dep. After the goroutine returns, transition state to `stopped`.
5. Update the in-memory SSO secret on the dep entry.
6. Start the dep lifecycle again with the new credentials (transition to `starting`).
7. Respond `{"ok":true}` when the dep reaches `ready` within `connect_timeout`. Respond `{"ok":false,"error":"<text>"}` on timeout or error.

The Podman secret is also replaced before this call (section 4.3 step 2), so the next daemon start reads the refreshed secret.

---

## 5. `sag agent setup --login-hook`

### 5.1 Synopsis extension

```
sag agent setup claude-code [...] [--login-hook yes|no]
sag agent setup pi         [...] [--login-hook yes|no]
```

The `--login-hook` flag follows the same question, marker, removal, and stored-answer rules as `--deny-rules` and `--guard` in PRD-devx 12, with one additional gate: agent setup asks the login-hook question only when `sag.yaml` holds at least one `aws-ssm` dependency. Without such a dependency it asks nothing and installs no hook, unless `--login-hook yes` is given explicitly.

| Answer | Flag | Prompt | Needed when |
|---|---|---|---|
| Login hook | `--login-hook yes\|no` | `Install session-start hook for sag dependency refresh? [y/N]` | The hook is absent, `sag.yaml` has at least one `aws-ssm` dependency, and `answers.json` has no `login_hook` value for the hook path. |

Plan conflict: none specific. The setup answer is stored in `answers.json` keyed by the hook file path.

Bootstrap runs before any dependency exists, so it never asks the login-hook question. It passes an explicit `--login-hook` through its answer mechanism, alongside `--deny-rules` and `--guard`.

### 5.2 Claude Code hooks

When the `--login-hook` answer is `yes`, agent setup writes two hook entries to `<dir>/settings.json`.

**`SessionStart` entry** (fires once when a session starts):

```json
{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "sag dependency refresh --expired --quiet --detach",
            "timeout": 30
          }
        ]
      }
    ]
  }
}
```

The `--detach` flag causes the hook to exit 0 immediately. The detached child runs in the background and logs to `<cfg>/logs/credential-refresh.log`. The 30-second timeout covers the hook startup; the actual refresh runs after the hook exits.

**`PreToolUse` entry** (fires before each tool call):

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": ".*",
        "hooks": [
          {
            "type": "command",
            "command": "sag dependency refresh --expired --quiet",
            "timeout": 150
          }
        ]
      }
    ]
  }
}
```

The `PreToolUse` entry does not use `--detach`. It blocks until the refresh completes or times out. The 150-second timeout covers the 120-second login deadline plus margin.

**Shape assumption:** Claude Code 2.1.332 reads `hooks.SessionStart` as an array of matcher objects, and `hooks.PreToolUse` as an array of objects with a `matcher` string. Each hook entry has `type: "command"`, a `command` string, and an optional `timeout` in seconds. This shape is assumed from Claude Code 2.1.332 behavior. Mark for verification in AC CL-AC10.

Agent setup uses the JSON write rule of PRD-devx 12.4 for this write.

**Identification and migration:** Agent setup identifies the SAG `SessionStart` entry by the `command` string `sag dependency refresh --expired --quiet` (without `--detach`) or `sag dependency refresh --expired --quiet --detach`. When it finds the form without `--detach`, it replaces the entry in-place with the new command and timeout 30. When it finds the up-to-date form, it writes `ok login-hook claude-code` and skips the write.

Agent setup identifies the SAG `PreToolUse` entry by the `matcher` and `command` string `sag dependency refresh --expired --quiet`. When it finds the entry with timeout 300, it updates the timeout to 150 in-place. When it finds the entry with timeout 150, it writes `ok login-hook claude-code` and skips the write.

A second run after migration writes `ok login-hook claude-code` and leaves the file unchanged.

An outdated entry needs no new answer. Agent setup updates it without `--login-hook` and without a prompt. The update keeps all other fields of the entry. Only an absent entry needs `--login-hook yes` or a yes answer.

**`--quiet` output contract:** `sag dependency refresh --expired --quiet` writes no stdout. Claude Code reads the stdout of a `SessionStart` hook and adds it to the session context. An empty stdout adds nothing to the context.

**Non-blocking on failure:** Claude Code 2.1.332 adds the stderr of a failed `SessionStart` hook to the session context but does not block the session. A non-zero exit from the hook does not prevent the agent from starting. The `--detach` flag ensures the `SessionStart` hook exits 0 before the browser opens for `aws sso login`.

### 5.3 pi session-start extension

When the `--login-hook` answer is `yes`, agent setup writes `<dir>/extensions/sag-login.ts`.

pi 1.6.1 fires a `session_start` event in its extension API at the start of each agent session. The event name is `session_start`, confirmed at `types.d.ts:1239` in the `@earendil-works/pi-coding-agent` package.

Line 1 of the file is the marker `// managed by sag agent setup`. A second run replaces only a file with this marker in line 1.

The extension uses `spawn` from `child_process` and awaits the child exit asynchronously within the `session_start` handler. Standard input is `/dev/null`. Standard output is suppressed. Standard error is forwarded.

Agent setup creates `<dir>/extensions` with mode 0700 when it is absent (same as the guard).

---

## 6. Security

### 6.1 `logins.<key>.command` on the host

The `logins.<key>.command` argv is an operator-controlled list in `sag.yaml`. The host runs this argv at refresh time. The container cannot write `sag.yaml` because the config volume is mounted read-only (`:ro` in `ConfigVolume`, `internal/deploy/deploy.go`). The container cannot inject a login command. No additional restriction is needed.

### 6.2 Reload socket

The reload socket `/var/lib/sag/reload.sock` is owned by uid 65532 and mode 0600. Only processes running as uid 65532 inside the container can connect. The daemon verifies the dep name and the identity fields (section 4.5) before updating any state. An unknown dep name gives `{"ok":false,"error":"dependency <dep>: not found"}` and no state change. An identity mismatch gives `{"ok":false,"error":"dependency <dep>: secret identity mismatch"}` and no state change.

The socket is on the state volume (`/var/lib/sag`, `noexec`). A Unix domain socket is not an executable and is not affected by `noexec`.

### 6.3 Credential exposure

The SSO secret JSON passed on stdin to `sag dep reload` is logged by no component. The `podman exec -i` call carries no secret on the command line. The daemon handler passes the secret values to the scrubber before writing any log line.

### 6.4 Bootstrap read of `~/.aws/config`

Bootstrap reads `~/.aws/config` for profile names only. It reads no token, no key, and no secret value. D-cl-12 applies: SAG never writes to `~/.aws`.

### 6.5 Residual risks

- **R-cl-1.** T8 reads the Podman secret `sag-dep-<dep>.sso` and obtains the SSO access token. The registered login command runs on the host at token refresh time. The operator controls the command. SAG runs it verbatim.
- **R-cl-2.** A `SessionStart` hook that fails adds its stderr to the Claude Code session context. A failing `aws sso login` command may print provider error messages. These messages are not secret values and are not scrubbed.
- **R-cl-3.** The reload socket accepts connections from any process running as uid 65532 in the container. A compromised container process (not the daemon) could send a crafted secret. The identity validation of section 4.5 rejects a secret whose `accountId`, `roleName`, `region`, or `startUrl` differs from the loaded secret, limiting injection to a fresh token for the same identity. This is in the same risk class as the container reading Podman secrets directly.

---

## 7. Acceptance criteria

Each criterion is testable and must be able to fail.

Fixtures use placeholder values only: profile names `myprofile`, `alpha`, `beta`; instance ID `i-0000000000000000`; region `us-east-1`.

| ID | Criterion | Kind | Phase |
|---|---|---|---|
| CL-AC1 | `sag config check` exits 0 for a `logins` map with one valid `aws/myprofile` entry and a non-empty `command`. | unit | A |
| CL-AC2 | `sag config check` exits 1 and prints the exact error text for each rule of section 2.2: a missing `/`, an unknown provider, an absent `command`, a non-list `command`, an empty `command[0]`, and an unknown field. Use one `sag.yaml` fixture per rule. | unit | A |
| CL-AC3 | `sag dependency login aws/myprofile -- granted sso login --profile myprofile` exits 0 and writes `ok login aws/myprofile`. `sag.yaml` holds `logins.aws/myprofile.command: [granted, sso, login, --profile, myprofile]`. A second run with a different command replaces the entry. | unit | A |
| CL-AC4 | `sag dependency login aws/myprofile --default` exits 0 and writes `ok login aws/myprofile default`. `sag.yaml` has no `logins.aws/myprofile` key after the call. Running `--default` for an absent key exits 0. | unit | A |
| CL-AC5 | `sag dependency login aws/myprofile` without `--` or `--default` exits 2 and prints the usage line. `sag dependency login aws/myprofile --` without `<argv>` exits 2. No `sag.yaml` change occurs on either call. | unit | A |
| CL-AC6 | `sag dependency refresh --expired` with two dependencies on the same profile and a valid non-expired token exits 0, prints nothing, and runs no login command. With a fixture where the token is expired, it runs the login command exactly one time for that profile (not once per dependency), writes both Podman secrets, and exits 0. The login command receives stdin from `/dev/null`. | unit | A |
| CL-AC7 | With an expired token and no terminal (stdin redirected to `/dev/null`, no `/dev/tty`), `sag dependency refresh --expired` runs the login command. When the login command exits non-zero, `sag dependency refresh --expired` exits 3 with the exact message `refuse login aws/<profile>: command exited <code>; run sag dependency refresh --expired on a terminal`. When the login command exits 0, `sag dependency refresh --expired` exits 0. When the login command takes longer than 120 seconds, it is killed and `sag dependency refresh --expired` exits 3 with the same message. When SIGINT or SIGTERM arrives, the login command is stopped and the call exits 3 with the same message. | unit | A |
| CL-AC8 | `sag dependency refresh --expired --quiet` with an expired token and a stub login command that exits 0: exits 0, produces no stdout, and writes the secret. With a stub login command that exits 1 and no terminal: exits 3, produces no stdout, and writes the error message to stderr. When the host lock is held by another process, `sag dependency refresh --expired --quiet` exits 3 within the 120-second deadline with `refuse lock: run sag dependency refresh --expired on a terminal`. `sag dependency refresh --expired --detach` exits 0 immediately without waiting for the refresh to complete; the detached child logs errors to `<cfg>/logs/credential-refresh.log`. | unit | A |
| CL-AC9 | `sag dep reload <dep>` on the host exits 2. Inside the container, with a fake daemon that listens on a temp Unix domain socket and responds `{"ok":true}`, `sag dep reload <dep>` exits 0. The fake receives the dep name and the base64 secret from the request. With a fake that responds `{"ok":false,"error":"token invalid"}`, `sag dep reload` exits 1. With no socket present, `sag dep reload` exits 1 within 10 seconds. | unit | A |
| CL-AC10 | Stub part: `sag agent setup claude-code --login-hook yes` adds the `SessionStart` hook entry to `settings.json` with `type: command`, `command: sag dependency refresh --expired --quiet --detach`, and `timeout: 30`. It also adds the `PreToolUse` hook entry with `command: sag dependency refresh --expired --quiet` and `timeout: 150`. A second run leaves the file unchanged. When `settings.json` has a `SessionStart` entry with the old command (without `--detach`) or old timeout (300), agent setup replaces it in-place. When `settings.json` has a `PreToolUse` entry with timeout 300, agent setup updates it to 150 in-place. Both updates also run without `--login-hook` and without a terminal, and keep `type: command`. `--login-hook no` does not add either entry. With an `aws-ssm` dependency in `sag.yaml`, without a terminal and without `--login-hook`, agent setup exits 3 and names `--login-hook`. Real-harness part (phase A, Claude Code 2.1.332): after `agent setup claude-code --login-hook yes`, start a new `claude -p` session. A stub `sag` on `PATH` writes a marker file when called with `dependency refresh --expired --quiet --detach`. Assert the marker file exists after the session starts. | devx | A |
| CL-AC11 | `sag agent setup pi --login-hook yes` writes `<dir>/extensions/sag-login.ts` with the marker in line 1. The file uses `spawn` from `child_process` and handles the `session_start` event by running `sag dependency refresh --expired --quiet` asynchronously. A second run leaves the file unchanged. `--login-hook no` does not write the file. | devx | A |
| CL-AC12 | Bootstrap with a test `~/.aws/config` that holds two SSO profiles `alpha` and `beta` prints one `info aws profile <profile> found` block per profile in the next-step output. With `az` in `PATH` (stub), bootstrap prints `info az cli found; not supported in this version`. With `gcloud` in `PATH` (stub), bootstrap prints `info gcloud cli found; not supported in this version`. Bootstrap exits 0 in all cases. | devx | A |
| CL-AC13 | Bootstrap with no SSO profiles in `~/.aws/config` and no `az` or `gcloud` in `PATH` prints no `info` lines related to cloud CLIs. | devx | A |
| CL-AC14 | The in-daemon reload path: a fake daemon listens on a Unix domain socket. After `sag dependency refresh --expired` writes a new Podman secret, it sends a reload request for each dependency on the refreshed profile. Each request carries the dep name and the new secret. The fake responds `{"ok":true}`. `sag dependency refresh --expired` prints `ok dependency <dep> secret sag-dep-<dep>.sso` for each dep and exits 0. | unit | A |
| CL-AC15 | The daemon reload handler: inject a fake SSO portal and a fake SSO OIDC server. Start the daemon with an expired SSO secret. Send a reload request on `/var/lib/sag/reload.sock` with a refreshed SSO secret whose identity fields match. Assert that the daemon cancels the running Start, waits for it to return, then restarts with the new credentials, and responds `{"ok":true}` after the dep reaches `ready`. Assert that subsequent `SELECT 1` on the dependent resource returns `1`. | e2e | A |
| CL-AC16 | `sag dependency refresh --expired --quiet` produces no stdout when: no token is expired; a token is expired and the login command exits 0; a token is expired and the login command exits non-zero (exit 3, no stdout); the lock wait times out (exit 3, no stdout). All cases: errors go to stderr only. `sag dependency refresh --expired --quiet --detach` produces no stdout and exits 0 immediately. | unit | A |
| CL-AC18 | Two concurrent `sag dependency refresh --expired` calls on one profile: the first caller takes the host lock and runs the login command. The second caller waits for the lock (unbounded, no `--quiet`). After the first completes, the second finds a valid token and runs no login command. Use a stub login command with an atomic counter. Assert the counter equals 1 after both calls complete. With `--quiet`, the second caller's lock wait is bounded by the 120-second deadline. When the first caller holds the lock past the deadline, the second caller exits 3 with `refuse lock: run sag dependency refresh --expired on a terminal`. | unit | A |
| CL-AC19 | A reload request arrives while the dep Start is in progress (simulated by a slow fake Start stub). The reload handler cancels the running Start, waits for it to return, and then starts with the new token. Assert no concurrent Stop and Start. Run with `go test -race`. | unit | A |
| CL-AC20 | The daemon reload handler rejects a secret whose `accountId`, `roleName`, `region`, or `startUrl` differs from the loaded secret. Each mismatch gives `{"ok":false,"error":"dependency <dep>: secret identity mismatch"}` and no state change. Assert the dep stays in its current state. | unit | A |
| CL-AC21 | `sag dependency create <dep> --kind aws-ssm --target <id> --region <region>` without `--profile` exits 1 and prints the exact text `aws profile not found: (empty); available profiles: <list>` where `<list>` names each SSO profile from a fixture `~/.aws/config`. With a config that has no SSO profiles, the list is empty. | unit | A |
| CL-AC22 | `sag dependency delete dep-a` when `dep-a` is the only dependency using profile `myprofile` removes `logins.aws/myprofile` from `sag.yaml`. When a second dependency `dep-b` also uses `myprofile`, `dependency delete dep-a` leaves `logins.aws/myprofile` in `sag.yaml`. When no `logins.aws/myprofile` entry exists, `dependency delete dep-a` exits 0 without error. | unit | A |
| CL-AC23 | `sag agent setup claude-code --deny-rules no` with no `aws-ssm` dependency in `sag.yaml` and no terminal exits 0 and writes no hook. `sag agent setup pi --shell-profile no --guard no` with no `aws-ssm` dependency and no terminal exits 0 and writes no hook. With one `aws-ssm` dependency and no `--login-hook` flag and no terminal, both exit 3 and name `--login-hook`. | unit | A |
