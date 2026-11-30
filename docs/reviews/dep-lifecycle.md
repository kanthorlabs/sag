# Dependency lifecycle: gate record

Commit under test: `ada51a0`. Specification: `docs/PRD-dep-lifecycle.md`.

## Scope

- The daemon owns the lifecycle of each `aws-ssm` dependency: states `starting`, `ready`, `reconnecting`, `login_required`, `stopped`.
- Renewal 10 minutes before the earlier deadline of the access token and the role credentials. A non-auth error retries after 60 s.
- Encrypted token store `/var/lib/sag/deps/<dep>.sso.enc` (AES-256-GCM, key from `sag-master-key`). A restart uses the stored token.
- Socket operations `status` and `refresh`. `sag dep status --json` (internal).
- MCP tools `dependency_status` and `dependency_refresh`, registered only when `sag.yaml` declares a dependency.
- Host `sag credential refresh --expired` asks the daemon first and logs in only for a dependency in `login_required`.
- Claude Code `PreToolUse` hook on `mcp__sag__.*` next to the `SessionStart` hook.

## Defects found by the gate and fixed

- `sag credential refresh --expired` held the host lock, then waited on the same lock through a second descriptor. Each run hung. The `--expired` path now builds the configuration without the lock.
- With `--quiet`, a flag or usage error still exited 2. Each exit 2 now maps to 1 when `--quiet` is set.
- A lazy `CreateToken` during start did not reach the token store. A token observer now writes each renewal.
- The daemon always registered the two dependency tools, so `tools/list` held 6 tools and AC30 failed. The tools now appear only with a dependency.
- The pi extension test ran the `sag` binary of the host. It now runs a stub `sag` from a temporary `PATH`.

## Gate, phase B (Debian 13)

| Check | Exit |
|---|---|
| make test | 0 |
| make e2e LAYER=6 PG=17 | 0 |
| devx Install | 2: DXAC05 only |
| devx Main | 2: DXAC36 `uid0_exits_one` only |
| devx unit | 0 |
| devx Pins | 0 failed tests |
| CI on `ada51a0` | all jobs pass |

LC-AC10, LC-AC11 and LC-AC15 pass in the container SSM e2e. LC-AC15 restarts the service and reads `SELECT 1` through the dependency with no new `CreateToken` call.

DXAC05 and DXAC36 `uid0_exits_one` need passwordless `sudo`. The gate host has no `sudo` rule for the test user, so each `sudo` call prints `a password is required`. The change does not touch these checks.

## Not run

- LC-AC16 runs only in phase A with the real Claude Code harness. The phase A gate needs a macOS machine without a SAG install.
- DXAC05 and DXAC36 `uid0_exits_one` on a host with the `sudo` rule.
