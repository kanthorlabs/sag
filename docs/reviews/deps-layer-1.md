# Resource dependencies: gate record

Commit under test: `527cdd9`. Specification: `docs/PRD-deps.md`.

## Scope

- Generic dependency framework: `core.Dependency`, `sag.yaml` `dependencies` and `via`, supervisor (start order, health probe, reconnect backoff, partial availability, `Shutdown`).
- Kind `aws-ssm`: in-process Session Manager port forwarding (own codec, data channel on `coder/websocket`), SSO credentials from the Podman secret `sag-dep-<dep>.sso` with in-memory renewal (`internal/secret/awssso`).
- CLI: `sag credential create <dep> --kind aws-ssm`, `sag credential refresh <dep>`, `--via <dep>`, in-use refusal and secret removal on delete.
- A resource with a dependency dials only through the dependency, and its hostname resolves on the remote side.

## Conformance evidence

- Golden vectors: the official `src/message` package of session-manager-plugin `6430675a` decoded and re-encoded 12 of 15 messages byte for byte, matched 5 of 5 JSON payloads and rejected 5 of 5 negative vectors. The 3 empty-payload vectors are decode-only: the official serializer cannot encode an empty payload, and the client never sends one.
- A strict fake agent enforces each protocol point of the official plugin.

## Gate, phase A (macOS arm64)

| Check | Exit |
|---|---|
| gofmt | clean |
| go vet, go vet devxe2e | 0, 0 |
| devxtest unit, contract-check, make test | 0, 0, 0 |
| go test -race ./... | 0 |
| DP-AC16 (`-tags e2e`, Podman, PostgreSQL) | 0 |
| devx-unit | 0 |
| e2e-matrix PG 14 17 19 | 0 |
| Full AC report | Gate layer 10 phase A: PASS; DP-AC29 PASS |

## Gate, phase B (Debian 13 amd64)

| Check | Exit |
|---|---|
| make test, go test -race ./... | 0, 0 |
| DP-AC16 | 0 |
| e2e PG 17 | 0 |
| Full AC report, suites Install, Main, Pins, unit at `527cdd9` | Gate layer 10 phase B: PASS; DP-AC29 PASS |

## Fail-ability of DP-AC29

With the dependency secret mount removed from the container arguments, DP-AC29 fails. With the code restored, it passes.

## Not covered by the gate

- DP-AC32: real AWS (bastion instance, SSO, RDS). The operator runs it.
