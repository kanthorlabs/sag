# AGENTS.md

## Project

SAG is a container gateway. AI coding agents (Claude Code, pi) connect over MCP with a JWT bearer token and TLS. SAG holds all database credentials in Podman secrets or AWS Secrets Manager. Agents send read-only SQL queries. SAG executes each query under enforced read-only controls and returns data only.

Module path: `github.com/kanthorlabs/sag`. Build requires cgo. Supported platforms: macOS arm64, Linux amd64, Linux arm64.

## Build

```sh
CGO_ENABLED=1 go build -trimpath -o bin/sag ./cmd/sag
```

## Test

Run these commands before each commit:

```sh
gofmt -l .              # must print nothing
go vet ./...            # must exit 0
go test -count=1 ./...
```

Run integration tests against a live PostgreSQL container:

```sh
make test-integration PG=17
```

Do not run these targets — they require Podman and build container images:

| Target | Purpose |
|---|---|
| `make e2e` | Build the image; run the main acceptance suite against one PostgreSQL version |
| `make e2e-matrix` | Run the main suite against PostgreSQL 14, 17, and 19 in parallel |
| `make e2e-devx` | Run devx acceptance criteria on the dev machine; requires a running Podman machine |
| `make e2e-devx-unit` | Run devx unit checks (Node.js and Go); does not require Podman |

## Code rules

- Keep the code `gofmt`-clean and `go vet`-clean.
- Do not add code comments. Names, structure, and types make behavior clear.
- Prefer the standard library. Add a dependency only when it is the hardened, idiomatic choice for a complex task.
- Keep one responsibility per component.

## Naming

- Name each file, package, type, interface, and function after the one responsibility it has.
- A reader must know what the thing does from its name alone.
- If no short name fits, split the component. Split also when the name uses "And", "Or", two joined verbs, or a vague word: Manager, Util, Helper, Handler, Data, Info, Misc.
- Do not name a thing after a ticket, a layer, a phase, an acceptance criterion, or a test number. Bad: `dp29StartProxy`, `l4Helper`. Good: `startFakeSSMAgentProxy`.
- Exception: only a name that `e2e/cmd/acreport` or the Makefile matches keeps the AC ID.
  - Register devx entry functions in `e2e/devx/acs.go`. Example: `DXAC01_Bootstrap` is registered under `DX-AC01`.
  - Register main e2e subtest names in `e2e/acs.go`. Example: `AC01_ConfigCheckRejects` is registered under `AC01`.
  - Wrapper functions, helpers, and test files follow the main rule.
  - Name a test file after its job. Example: `e2e/config_check_rejects_test.go` holds `AC01_ConfigCheckRejects`.

## Testing

- `docs/PRD.md`, `docs/PRD-devx.md`, `docs/PRD-deps.md` and `docs/PRD-groups.md` are the source of truth. Fix the product when it differs from an acceptance criterion. Never weaken an assertion that an acceptance criterion demands.
- A test that cannot fail does not count. For each new test, break the product, see the test fail, then restore.
- Never print secrets, DSNs, tokens, or JWTs in test output.

## Commits and PRs

Use conventional commits: a lowercase type, an optional scope in parentheses, a colon, a space, and a lowercase description. Examples: `docs: README`, `feat(awssm): AWS Secrets Manager backend`, `fix(ssm): dial deadline on data channel`.

- Do not add attribution lines to commits or PR bodies.
- Never push to `main`. Never force-push a shared branch.

## Public repository

Do not write employer names, personal paths, private hostnames, IP addresses, or internal tool names into repository text.
