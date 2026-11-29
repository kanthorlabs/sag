# Cloud login: gate record

Commit under test: `d782bbd`. Specification: `docs/PRD-cloud-login.md`.

## Scope

- `sag.yaml` `logins.<provider>/<profile>.command`: a registered login command for each cloud profile.
- `sag credential login <provider>/<profile> -- <argv>` and `--default`.
- `sag credential refresh --expired [--quiet]`: one login for each expired profile under the host lock, then a reload of each dependency on that profile.
- `sag dep reload <dep>` (internal): the new SSO secret goes to the running daemon through a Unix socket. SAG does not restart.
- `sag agent setup <harness> --login-hook yes|no`: a Claude Code `SessionStart` hook and a pi `session_start` extension that run `sag credential refresh --expired --quiet`.
- Bootstrap detects the `aws` CLI and the SSO profiles of `~/.aws/config`, and reports `az` and `gcloud` as not supported.

## Defects found by the gate and fixed

- A new mandatory login-hook question made each non-interactive `agent setup` exit 3. The question now applies only when `sag.yaml` holds an `aws-ssm` dependency (CL-AC23).
- The aws-ssm check matched text in `sag.yaml`. It now reads the YAML value.
- A second `agent setup` without flags printed a skip line for the login hook. The skip line now prints only for an explicit `no`.
- CL-AC15 was registered under a nested name that the report did not match.

## Gate, phase B (Debian 13)

| Check | Exit |
|---|---|
| make test | 0 |
| make e2e LAYER=6 PG=17 | 0 |
| devx Install, Main, Pins | 0 failed tests |
| devx unit | 0 |
| Full report, all suites at `d782bbd` | PASS |

CL-AC15 (reload, then `SELECT 1` through the dependency) passes in the container SSM e2e.

## Not run

- CL-AC10 and CL-AC11 run only in phase A with the real harnesses. The phase A gate needs a macOS machine without a SAG install.
