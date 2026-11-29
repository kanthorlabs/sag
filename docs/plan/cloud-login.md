# Cloud Login: Implementation Plan

| Item | Value |
|---|---|
| Goal | Automatic SSO token refresh at agent session start, with no daemon restart. |
| ACs | CL-AC1 .. CL-AC16, CL-AC18 .. CL-AC22 |
| PRD sections | PRD-cloud-login.md all; PRD-deps 6.2 (superseded parts); PRD-devx 12 |
| Decisions | D-cl-1 .. D-cl-12 |
| Agent pool | 3 (CLAUDE.local.md) |

Each layer is the smallest verifiable slice that builds on a working base.

---

## Layer 1: Config schema and validation

**Goal:** `sag config check` accepts and rejects the `logins` map.

**Files:**

| File | Change |
|---|---|
| `internal/config/schema.go` | Add `Logins map[string]LoginEntry` field to `Config`. Add `LoginEntry` struct with `Command []string`. |
| `internal/config/config.go` | Add `logins` YAML key parsing. Add validation rules of PRD-cloud-login 2.2. |
| `internal/config/testdata/logins-valid.yaml` | Fixture: one valid `aws/<profile>` entry. |
| `internal/config/testdata/logins-no-slash.yaml` | Fixture: key without `/`. |
| `internal/config/testdata/logins-unknown-provider.yaml` | Fixture: provider `gcp`. |
| `internal/config/testdata/logins-no-command.yaml` | Fixture: absent `command`. |
| `internal/config/testdata/logins-not-list.yaml` | Fixture: `command` as a string. |
| `internal/config/testdata/logins-empty-argv0.yaml` | Fixture: `command[0]` is empty. |
| `internal/config/testdata/logins-unknown-field.yaml` | Fixture: extra field `timeout`. |

**ACs covered:** CL-AC1, CL-AC2.

**Tests:**

| AC | Test | File |
|---|---|---|
| CL-AC1 | `TestLoginValid`: load `logins-valid.yaml`; assert exit 0 and `Logins["aws/myprofile"].Command == ["aws","sso","login","--profile","myprofile"]`. | `internal/config/config_test.go` |
| CL-AC2 | `TestLoginRejectsEachRule`: load each reject fixture; assert exit 1 and exact error text. One sub-test per fixture. | `internal/config/config_test.go` |

**Gate:** `go test -count=1 ./internal/config/...` exits 0.

---

## Layer 2: `sag credential login` command

**Goal:** Operators register and remove custom login commands.

**Files:**

| File | Change |
|---|---|
| `internal/credential/login.go` | `RegisterLogin(ctx, name, argv, cfgDir string) error` and `RemoveLogin(ctx, name, cfgDir string) error`. Read, mutate, write `sag.yaml` with atomic rename. Run config check after write. |
| `internal/cli/credential.go` | Add `credentialLogin` function. Dispatch `sag credential login <key> -- <argv>...` and `sag credential login <key> --default`. |
| `internal/cli/cli.go` | Add `{path: []string{"credential", "login"}, run: credentialLogin, kind: kindHostOnly}`. |

**ACs covered:** CL-AC3, CL-AC4, CL-AC5, CL-AC22.

Fixtures use placeholder values only: profile names `myprofile`, `alpha`, `beta`; instance ID `i-0000000000000000`; region `us-east-1`.

**Tests:**

| AC | Test | File |
|---|---|---|
| CL-AC3 | `TestRegisterLogin`: call `RegisterLogin` with `aws/myprofile` and `[granted, sso, login, --profile, myprofile]`; assert `sag.yaml` holds the entry; call again with a different command; assert replacement. | `internal/credential/login_test.go` |
| CL-AC4 | `TestRemoveLogin`: call `RegisterLogin` then `RemoveLogin`; assert the key is absent; call `RemoveLogin` again; assert exit 0. | `internal/credential/login_test.go` |
| CL-AC5 | `TestLoginUsage`: call `credentialLogin` without `--`; assert exit 2 and usage line; call with `--` and no argv; assert exit 2. | `internal/cli/credential_login_test.go` |
| CL-AC22 | `TestDeleteDepCleansLogins`: delete `dep-a` (sole user of `myprofile`); assert `logins.aws/myprofile` absent. With `dep-b` also on `myprofile`, delete `dep-a`; assert entry stays. With no `logins` entry, delete exits 0. | `internal/credential/login_test.go` |

**Gate:** `go test -count=1 ./internal/credential/... ./internal/cli/...` exits 0.

---

## Layer 3: `sag credential refresh --expired [--quiet]`

**Goal:** One command refreshes all expired SSO tokens, grouped by profile, with the correct exit codes and output contract.

**Files:**

| File | Change |
|---|---|
| `internal/credential/refresh_expired.go` | `RefreshExpired(ctx context.Context, opts RefreshExpiredOptions) error`. Groups deps by profile. Checks expiry (absent, expired, or within 60 min). Selects command from `logins` map. Runs login with stdin from `/dev/null`. Writes secrets. Calls `DepReloadFn` per dep when non-nil. |
| `internal/credential/refresh_expired.go` | `RefreshExpiredOptions`: `CfgDir`, `HomeDir`, `Backend`, `Quiet bool`, `DepReloadFn func(ctx, name string, secret []byte) error`, `Out`, `Err`. |
| `internal/cli/credential.go` | Extend `credentialRefresh` to accept `--expired` and `--quiet`. When `--expired` is set, call `RefreshExpired`. When neither `--expired` nor a dep name is given, exit 2. |

**ACs covered:** CL-AC6, CL-AC7, CL-AC8, CL-AC16, CL-AC18.

**Tests:**

| AC | Test | File |
|---|---|---|
| CL-AC6 | `TestRefreshExpiredGroupsByProfile`: two deps on same profile; valid token fixture; assert login command runs zero times. Expired token fixture; assert login command runs once and both secrets are written. | `internal/credential/refresh_expired_test.go` |
| CL-AC7 | `TestRefreshExpiredNoTerminalLoginFails`: expired token; login stub exits 1; no `/dev/tty`; assert exit 3 and exact message. Login stub exits 0; assert exit 0. | `internal/credential/refresh_expired_test.go` |
| CL-AC8 | `TestRefreshExpiredQuiet`: `--quiet` with login stub exits 0; assert no stdout, secret written, exit 0. `--quiet` with login stub exits 1 and no terminal; assert no stdout, error on stderr, exit 3. | `internal/cli/credential_refresh_test.go` |
| CL-AC16 | `TestRefreshExpiredQuietNoStdout`: for all three outcomes (no refresh needed, refresh ok, refresh fail), assert stdout is empty. | `internal/credential/refresh_expired_test.go` |
| CL-AC18 | `TestRefreshExpiredConcurrentLock`: two goroutines call `RefreshExpired` with an expired token and a stub login command that increments an atomic counter. Assert the counter equals 1 after both goroutines return. | `internal/credential/refresh_expired_test.go` |

**Gate:** `go test -count=1 ./internal/credential/... ./internal/cli/...` exits 0.

---

## Layer 4: `sag dep reload` and daemon reload socket

**Goal:** The host can update the in-memory SSO token of a running dependency without a daemon restart.

**Files:**

| File | Change |
|---|---|
| `internal/daemon/reload_socket.go` | `ReloadServer`: creates `/var/lib/sag/reload.sock` (uid 65532, mode 0600), accepts connections, reads request JSON, calls `DepSupervisor.Reload`, writes response JSON. |
| `internal/daemon/dep_supervisor.go` | Add `Reload(ctx context.Context, name string, secret awssso.SSOSecret) error`: updates in-memory SSO secret, registers new token values with scrubber, stops and restarts the dep lifecycle. |
| `internal/daemon/daemon.go` (or `serve.go`) | Start `ReloadServer` after `startDeps`. Shut it down when the daemon context is done. |
| `internal/cli/dep_reload.go` | `depReload(args []string, std IO) int`. Container-only. Reads JSON from stdin. Connects to `/var/lib/sag/reload.sock` with 10-second timeout. Sends request. Reads response. Exits 0 on `{"ok":true}`, 1 on error. |
| `internal/cli/cli.go` | Add `{path: []string{"dep", "reload"}, run: depReload, kind: kindInternal}`. |
| `internal/credential/refresh_expired.go` | Wire `DepReloadFn` to `podman exec -i sag sag dep reload <dep>` via `podman.Runner`. |

**ACs covered:** CL-AC9, CL-AC14, CL-AC15, CL-AC19, CL-AC20.

**Tests:**

| AC | Test | File |
|---|---|---|
| CL-AC9 | `TestDepReloadHostGivesExit2`: call `depReload` with `inContainer = false`; assert exit 2. `TestDepReloadConnectsToSocket`: start a fake Unix domain socket listener on a temp path; call `depReload`; assert request received; respond `{"ok":true}`; assert exit 0. Respond `{"ok":false,"error":"token invalid"}`; assert exit 1. No socket; assert exit 1 within 10 s. | `internal/cli/dep_reload_test.go` |
| CL-AC14 | `TestRefreshExpiredSendsReload`: expired token; login stub exits 0; `DepReloadFn` is a stub that records calls; assert called once per dep on the refreshed profile with the dep name and new secret bytes. | `internal/credential/refresh_expired_test.go` |
| CL-AC15 | `TestDaemonReloadUpdatesToken`: start daemon with an expired SSO secret and a fake SSO portal/OIDC server injected via httptest. Send a reload request on the socket with a refreshed SSO secret. Assert dep reaches `ready` and `SELECT 1` returns `1`. | `internal/daemon/reload_socket_test.go` |
| CL-AC19 | `TestReloadDuringSlowStart`: inject a fake Start stub that blocks for 200 ms. Send a reload request while Start is in progress. Assert the handler waits for Start to return before restarting. Assert no concurrent Stop and Start. Run with `go test -race`. | `internal/daemon/dep_supervisor_test.go` |
| CL-AC20 | `TestReloadIdentityMismatch`: send a reload request with each of `accountId`, `roleName`, `region`, `startUrl` changed one at a time. Assert each gives `{"ok":false,"error":"dependency <dep>: secret identity mismatch"}` and no state change. | `internal/daemon/reload_socket_test.go` |

**Gate:** `go test -count=1 -race ./internal/daemon/... ./internal/cli/... ./internal/credential/...` exits 0.

---

## Layer 5: Agent setup hooks and bootstrap detection

**Goal:** `--login-hook yes` installs the refresh hook in Claude Code and pi. Bootstrap suggests the setup.

**Files:**

| File | Change |
|---|---|
| `internal/agentsetup/login_hook.go` | `installLoginHookClaudeCode(opts Options, paths HarnessPaths) error`: writes `hooks.SessionStart` entry to `settings.json` with JSON write rule. `installLoginHookPi(opts Options, paths HarnessPaths) error`: writes `<dir>/extensions/sag-login.ts` with marker in line 1. |
| `internal/agentsetup/assets/pi/sag-login.ts` | Extension file: marker line 1; imports `spawn` from `child_process`; `pi.on("session_start", async () => { ... })` spawns `sag credential refresh --expired --quiet` with stdin `/dev/null` and awaits exit. |
| `internal/agentsetup/control.go` | Add `LoginHook` field to `Options`. Call `installLoginHookClaudeCode` or `installLoginHookPi` in `run` after `applyGuard`. |
| `internal/agentsetup/plan.go` | Add `login_hook` to `resolveAnswers` with the same stored-answer pattern as `guard`. |
| `internal/bootstrap/agents.go` | Pass `--login-hook` through alongside `--deny-rules` and `--guard`. |
| `internal/bootstrap/next.go` | Add `suggestCloudLogins(state *State) []string` that reads `~/.aws/config`, finds SSO profiles, and returns suggestion lines. Add `detectUnsupportedCLIs(state *State) []string` for `az` and `gcloud`. Print results in the bootstrap next-step output. |

**ACs covered:** CL-AC10, CL-AC11, CL-AC12, CL-AC13, CL-AC21.

**Tests:**

| AC | Test | File |
|---|---|---|
| CL-AC10 | Stub part: `TestInstallLoginHookClaudeCode`: call with `LoginHook=yes`; assert `hooks.SessionStart[0].hooks[0]` has `type=command`, `command=sag credential refresh --expired --quiet`, `timeout=300`. Second call: assert no change. `LoginHook=no`: assert no entry. No terminal and no flag: assert exit 3 and `--login-hook` named. Real-harness part (phase A): `CLAC10_LoginHookFires` starts a `claude -p` session after `agent setup --login-hook yes`; a stub `sag` on `PATH` writes a marker file; assert the marker file exists after session start. | `internal/agentsetup/login_hook_test.go`, `e2e/devx/login_hook_fires_test.go` |
| CL-AC11 | `TestInstallLoginHookPi`: call with `LoginHook=yes`; assert `sag-login.ts` exists with marker in line 1, uses `spawn` (not `spawnSync`), and handles `session_start`. Second call: assert no change. `LoginHook=no`: assert no file. | `internal/agentsetup/login_hook_test.go` |
| CL-AC21 | `TestCreateDepWithoutProfile`: call `credential create <dep> --kind aws-ssm --target <id> --region <region>` without `--profile` with a fixture `~/.aws/config` that has two SSO profiles `alpha` and `beta`; assert exit 1 and that the output contains `available profiles: alpha, beta`. With a config with no SSO profiles, assert the list is empty. | `internal/cli/credential_test.go` |
| CL-AC12 | `TestBootstrapSuggestsSSO`: bootstrap with a test `~/.aws/config` with profiles `alpha` and `beta`; assert two `info aws profile` blocks; stub `az` in PATH; assert `info az cli found; not supported in this version`; stub `gcloud`; assert the same pattern. | `internal/bootstrap/next_test.go` |
| CL-AC13 | `TestBootstrapNoSSO`: empty `~/.aws/config`; no `az` or `gcloud` in PATH; assert no `info` lines from cloud-login logic. | `internal/bootstrap/next_test.go` |

**Gate:** `make e2e-devx-unit` exits 0 and `go test -count=1 ./internal/agentsetup/... ./internal/bootstrap/... ./internal/cli/...` exits 0. Real-harness part of CL-AC10 runs in the phase A devx suite.
