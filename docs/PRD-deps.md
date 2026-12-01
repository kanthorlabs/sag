# SAG Resource Dependencies: PRD

| Field | Value |
|---|---|
| Owner | Aelita |
| Status | Draft v2 |
| Date | 2026-11-29 |
| Base | `docs/PRD.md` rev 17, `docs/PRD-devx.md` rev 9 |
| Decisions | D-dep-1 .. D-dep-15 (devx-decisions.md), design-resource-deps.md, design-resource-deps-verdicts.md, spike-ssm.md, spike-ssm-fidelity.md |

---

## 1. Scope

This document specifies the resource dependency framework for SAG and its first dependency kind: AWS SSM port forwarding to a remote host through an EC2 bastion instance (`AWS-StartPortForwardingSessionToRemoteHost`).

**In scope for this version:**

- Generic `Dependency` interface and supervisor in the daemon.
- The `aws-ssm` dependency kind with one SSM session per `DialContext`.
- One dependency per resource (`via` with one entry).
- PostgreSQL as the first dependent resource.
- SSO credentials stored in a Podman secret and renewed in memory by the daemon.
- `sag credential create`, `sag credential refresh`, and `sag credential delete` extensions for dependencies.
- `sag config check` extensions for dependencies.
- `resource test` through a dependency.
- Secret mount `sag-dep-<dep>.sso` added to the Quadlet and to `sag service start`.
- In-process SSM data-channel client on `github.com/coder/websocket`.

**Out of scope for this version:**

- SSH jumphost kind (design is complete; waits for a use case).
- Dependency chains (`via` on a dependency; topological sort).
- smux multiplexing (MuxPortForwarding).
- Idle teardown (no per-dependency `idle_timeout` field).
- MySQL or other resource kinds via a dependency.
- Multiple entries in `via` (more than one).
- `Refresher` interface implementation (interface is named; no call site in this version).
- Bind mounts of `~/.aws/config` or `~/.aws/sso/cache` into the container.
- File write-back for SSO token renewal (renewal result stays in memory only).

---

## 2. `sag.yaml` schema

### 2.1 Top-level `dependencies` map

```yaml
dependencies:
  prod-bastion:
    kind: aws-ssm
    target: i-0abc123def456    # EC2 instance ID of the bastion
    region: us-east-1
    profile: myprofile         # named profile in ~/.aws/config
    document: AWS-StartPortForwardingSessionToRemoteHost  # optional; default is this value
```

Field rules:

| Field | Type | Rule |
|---|---|---|
| `kind` | string | Required. Must be a registered dependency kind. |
| `target` | string | Required and non-empty. EC2 instance ID of the bastion. |
| `region` | string | Required and non-empty. AWS region string, for example `us-east-1`. |
| `profile` | string | Required and non-empty. Named AWS profile in `~/.aws/config`. |
| `document` | string | Optional. Default: `AWS-StartPortForwardingSessionToRemoteHost`. |

Name rule: the dependency name matches `^[a-z][a-z0-9-]{0,62}$`. `sag config check` rejects a name that does not match.

### 2.2 `via` on a resource

```yaml
resources:
  orders:
    kind: postgres
    via: [prod-bastion]
    connection: secret:sag-orders
    agents: [claude-code]
```

- `via` is a list of dependency names.
- `via` accepts at most one entry in this version. `sag config check` rejects a list with more than one entry with the error `resource <name>: via accepts at most one dependency in this version`.
- When `via` is absent or empty, the adapter uses the standard `net.Dialer`.

### 2.3 `sag config check` additions

`sag config check` applies these rules and prints one error line per violation. All existing rules of PRD 13.1 apply.

| Rule | Error text |
|---|---|
| `dependencies.<name>.kind` is absent or empty | `dependency <name>: kind is required` |
| `dependencies.<name>.kind` is not a registered kind | `dependency <name>: unknown kind <value>` |
| `dependencies.<name>.target` is absent or empty | `dependency <name>: target is required` |
| `dependencies.<name>.region` is absent or empty | `dependency <name>: region is required` |
| `dependencies.<name>.profile` is absent or empty | `dependency <name>: profile is required` |
| `dependencies.<name>` has an unknown key | `dependency <name>: unknown field <key>` |
| `dependencies.<name>.via` is set (layer 1 restriction) | `dependency <name>: via on a dependency is not supported in this version` |
| `resources.<name>.via` has more than one entry | `resource <name>: via accepts at most one dependency in this version` |
| `resources.<name>.via[0]` names a dependency not in `dependencies` | `resource <name>: via references unknown dependency <depname>` |
| Dependency name does not match `^[a-z][a-z0-9-]{0,62}$` | `dependency <name>: name must match ^[a-z][a-z0-9-]{0,62}$` |

`sag config check` exits 1 when at least one rule fails.

---

## 3. Generic contract

### 3.1 `core.Dependency`

Package `internal/core`.

```go
type Dependency interface {
    Kind() string
    Start(ctx context.Context) error
    Health(ctx context.Context) error
    Stop()
    DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}
```

Contract:

- `Start`: loads credentials from the secret and verifies they produce role credentials. Returns nil only when the dependency can forward a connection. The supervisor passes `connect_timeout` through `ctx`.
- `Health`: verifies the connection is alive. Returns an error when it is not.
- `Stop`: closes the underlying connection. Returns nil when the dependency is already stopped. The supervisor serializes `Stop` with `Start` and reconnect.
- `DialContext`: opens one connection to `addr` through the dependency. Returns `net.Conn` on success.

### 3.2 `core.Refresher` (named, not called in this version)

Package `internal/core`. Named as the layer 2 extension point for rotating credentials.

```go
type Refresher interface {
    Refresh(ctx context.Context) error
}
```

The supervisor discovers it by type assertion. No code in this version calls `Refresh`.

### 3.3 `core.ResourceConfig.Dial`

```go
type ResourceConfig struct {
    // ... existing fields ...
    Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}
```

When `Dial` is nil, the adapter uses `net.Dialer.DialContext`. When `Dial` is set, the adapter passes it to the driver's dialer hook. The adapter does not inspect the value or know its origin.

### 3.4 PostgreSQL adapter

The adapter sets `pgxpool.Config.ConnConfig.Config.DialFunc` to `cfg.Dial` when `cfg.Dial` is non-nil.

The pool sets `MaxConnIdleTime` to 15 minutes when the resource has a dependency. This value is below the SSM Session Manager default idle timeout of 20 minutes. The pool closes idle connections before SSM times them out, so pgx does not receive an unexpected EOF on a stale channel.

### 3.5 `core.DependencyFactory`

```go
type DependencyFactory interface {
    Kind() string
    Open(cfg DependencyConfig, upstream DialFunc) (Dependency, error)
}

type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)
```

Each dependency package registers a `DependencyFactory` at `init` time.

---

## 4. Dependency supervisor

Package `internal/daemon`. The supervisor owns the lifecycle of each named dependency.

### 4.1 State machine

Each dependency moves through these states: `stopped`, `starting`, `ready`, `reconnecting`, `stopping`.

The supervisor serializes all state transitions per dependency with a mutex.

### 4.2 Start order

```
daemon start:
  1. Load config and secrets (existing).
  2. For each aws-ssm dependency: load sag-dep-<dep>.sso; register token values
     with the scrubber (section 6.5).
  3. For each named dependency (sorted by name):
       supervisor.Start(dep, ctx with connect_timeout)
  4. For each resource (existing order):
       adapter.Open(ctx, cfg_with_dial, cred)
       adapter.Preflight(ctx)
```

A dependency that fails `Start` causes all resources that reference it to be unavailable immediately. The daemon starts and serves other resources. The supervisor begins reconnect backoff immediately.

### 4.3 Health probe

The supervisor probes each dependency every 30 seconds. For the `aws-ssm` kind, the probe sends a WebSocket ping and waits for the pong with a 5-second timeout. A timeout or error triggers reconnect.

### 4.4 Reconnect backoff

| Parameter | Value |
|---|---|
| Initial delay | 1 s |
| Backoff factor | 2× on each failure |
| Maximum delay | 60 s |
| Jitter | ±25 % of the delay |
| Retry limit | None; the supervisor retries until the daemon stops |

Sequence: 1 s, 2 s, 4 s, 8 s, 16 s, 32 s, 60 s, 60 s, …

The reconnect backoff is independent of `preflight.recheck_interval`.

### 4.5 Resource unavailability

When a dependency enters `reconnecting` or `stopped`, the daemon marks every resource whose `via` lists that dependency as unavailable. The agent-facing error code for a tool call on an unavailable resource is `resource_unavailable` (fixed text; not parameterized). The daemon log records the event.

When the dependency returns to `ready`, the daemon re-opens those resources through the existing open-and-preflight path of PRD 9.1.

### 4.6 `Stop` idempotence

`Stop` on a dependency in state `stopped` returns immediately with no error and no log line. The supervisor holds a mutex to prevent concurrent `Start` and `Stop`.

### 4.7 Shutdown order

```
daemon stop (SIGTERM):
  1. Stop accepting new MCP requests.
  2. Wait for in-flight requests to finish (up to statement_timeout + 2 s).
  3. For each resource (reverse of open order):
       resource.Close()   // drains and closes the pgx pool
  4. For each dependency (reverse of start order):
       supervisor.Stop(dep)
```

Resource pools drain first (step 3). No database connection closes before its resource pool closes. No SSM channel closes before all resource pools that use it are closed.

### 4.8 Partial availability

When one dependency fails, only the resources that list it in `via` become unavailable. The daemon continues to serve all other resources. The daemon log records which dependency and which resources are affected.

### 4.9 Daemon log events

The supervisor writes these log fields for each event. No credential values appear in log fields. The scrubber covers all dependency log lines.

| Field | Content |
|---|---|
| `dep_name` | Dependency name |
| `dep_kind` | Dependency kind |
| `dep_event` | `start`, `ready`, `unhealthy`, `reconnect`, `stop`, `start_failed` |
| `dep_duration_ms` | Duration of the transition in milliseconds |

---

## 5. `aws-ssm` dependency kind

Package `internal/dep/ssm`.

### 5.1 Config

```go
type SSMDepConfig struct {
    Target     string  // EC2 instance ID of the bastion
    Region     string
    Profile    string  // AWS named profile (used for operator messages only; not passed to SDK)
    Document   string  // default: "AWS-StartPortForwardingSessionToRemoteHost"
    SSOToken   SSOTokenSecret  // loaded from sag-dep-<dep>.sso
}
```

`SSOToken` holds the fields of the Podman secret (section 6.1).

### 5.2 `Start` and `Health`

`Start` calls `GetRoleCredentials` with `AccessToken`, `AccountId`, and `RoleName` from `SSOToken` to verify that the access token is valid and that the role exists. `Start` caches the resulting role credentials in memory. `Start` does not open a WebSocket or start an SSM session. It returns nil when `GetRoleCredentials` succeeds.

If `GetRoleCredentials` returns an authorization error and a `refreshToken` is present and `registrationExpiresAt` is in the future: `Start` calls SSO OIDC `CreateToken` with `grant_type=refresh_token` and retries `GetRoleCredentials` with the new access token. The new token values are registered with the scrubber immediately (section 6.5). No file is written.

If `GetRoleCredentials` or renewal fails because the SSO session has ended, `Start` returns the fixed text `aws sso session expired; run sag credential refresh <dep>`.

`Health` sends a WebSocket ping on the most recently opened data channel and waits 5 seconds for a pong. If no channel is open, `Health` calls `GetRoleCredentials` with the cached or renewed access token to verify that credentials are still valid. A failure causes `dep_event=unhealthy` and triggers reconnect.

When the cached role credentials approach expiry (less than 5 minutes remaining), the next `DialContext` call fetches fresh role credentials from `GetRoleCredentials` before calling `StartSession`.

### 5.3 `DialContext`

Each `DialContext` call:

1. Uses cached role credentials. Refreshes them through `GetRoleCredentials` if they are within 5 minutes of expiry.
2. Calls `ssm.StartSession` with `Target`, `DocumentName`, and parameters `portNumber` (port from `addr`) and `host` (host from `addr`).
3. Registers the `TokenValue` and the `token=` parameter of `StreamUrl` from the `StartSession` response with the scrubber (section 6.5).
4. Opens a WebSocket connection to `StreamUrl` using `github.com/coder/websocket`.
5. Runs the SSM data-channel handshake (section 5.4).
6. Returns a `net.Conn` backed by the data channel.

Returns an error when `StartSession` fails. The error text maps to fixed strings (section 5.6). The raw AWS error goes only to the scrubbed daemon log.

### 5.4 SSM data-channel protocol (normative)

The implementation must conform to the Session Manager Plugin protocol. These requirements are normative and derive from the official plugin source (github.com/aws/session-manager-plugin) and the fidelity review (spike-ssm-fidelity.md).

**Open data channel (B1, B2).**

- Send the `open_data_channel` payload as a WebSocket **text** frame containing JSON.
- The JSON object must include `TokenValue` (from `StartSession` response), `ClientId` (a stable per-process version 4 UUID, generated once at startup), and `ClientVersion` (`"1.1.61.0"`).
- The agent selects smux port forwarding when `ClientVersion` is `1.1.70` or later. SAG does not implement smux. Send a `ClientVersion` below `1.1.70` so that the agent selects basic port forwarding.
- Do not wrap this payload in a binary `ClientMessage` frame.

**Binary `AgentMessage` format.**

- Each binary frame carries one `AgentMessage` (also called `ClientMessage` in the official source).
- Encode fields in big-endian order: `HeaderLength` (4 bytes), `MessageType` (32 bytes, null-padded), `SequenceNumber` (8 bytes), `Flags` (8 bytes), `MessageId` (16 bytes, with half-swap: bytes[8:16] first, then bytes[0:8]), `PayloadDigest` (32 bytes, SHA-256 of payload), `PayloadType` (4 bytes), `PayloadLength` (4 bytes), `Payload` (variable).
- Validate the `PayloadDigest` on each received message. Return an error on mismatch (S13).
- Give each outgoing message a new random version 4 UUID as `MessageId`. A retransmission keeps the `MessageId` of the original message.

**Sequence numbers.**

- Maintain an `outSeqNum int64` (monotonically increasing; start at 0) for outgoing `input_stream_data` messages.
- Maintain an `inExpectedSeqNum int64` for incoming `output_stream_data` messages.
- The `handshake_response` is the first outgoing `input_stream_data` message. It takes sequence number 0, and the first data message takes 1.
- The agent sends `handshake_request` and `handshake_complete` as `output_stream_data` messages with their own sequence numbers. Count them in `inExpectedSeqNum`, so that the first data message from the agent follows them.
- The agent acknowledges and drops an incoming message with a sequence number that it already processed.
- The agent retransmits `handshake_request` when the acknowledge is late. Acknowledge a repeated handshake message again, and do not process it again. A second `handshake_response` stops the agent from processing further messages.
- The `TerminateSession` flag on close is an `input_stream_data` message. It takes the next outgoing sequence number.
- Buffer out-of-order incoming messages in an `IncomingMessageBuffer` (map from sequence number to payload) and deliver them in order (S4).

**Acknowledge (S1, S2).**

- Send an acknowledge message after each received `output_stream_data` message and after `handshake_complete`.
- Set `AcknowledgedMessageId` to the UUID string of the acknowledged message, applying the official half-swap decode: read bytes[8:16] as the first 8 bytes of the UUID, then bytes[0:8] as the last 8 bytes.
- Set `Flags` to `3` on all acknowledge messages (S2).

**Outgoing message buffer and retransmission (S3).**

- Maintain an `OutgoingMessageBuffer` keyed by outgoing sequence number.
- Retransmit unacknowledged `input_stream_data` messages when no ack arrives within the retransmission timeout.
- Remove entries from the buffer on receipt of a matching ack.

**Handshake (B3, B4, S10).**

- On receipt of `handshake_request`, send `handshake_response` with:
  - `ClientVersion`: `"1.1.61.0"`. The value is the same as in `open_data_channel`.
  - `ProcessedClientActions`: one entry per requested action with `ActionStatus` as an **integer** (`1` for Success, `3` for Unsupported). Do not use string values.
  - `Errors`: empty slice (not nil).
  - `ActionResult`: nil for Unsupported actions.
- Send an acknowledge message for `handshake_complete` before returning from the handshake loop (B4).

**Flag payloads (B5).**

- For `output_stream_data` messages with `PayloadType=10` (Flag), read the 4-byte big-endian flag value and act:
  - `1` (DisconnectToPort): return `io.EOF` from `Read`.
  - `2` (TerminateSession): return `io.EOF` from `Read`.
  - `3` (ConnectToPortError): return an error from `Read`.
- Do not append flag payloads to the read buffer.

**Pause and start publication (S5).**

- On `pause_publication`: set a gate that blocks subsequent `Write` calls.
- On `start_publication`: clear the gate.

**WebSocket ping keepalive (S6).**

- Start one goroutine per data channel that sends a WebSocket ping frame every 5 minutes.
- Cancel the goroutine when `Close` is called.

**TerminateSession on Close (S7).**

- Store the agent version from the `handshake_request` payload.
- On `Close`, when the agent version is greater than `"2.3.722.0"`, send a Flag message with `TerminateSession` (`PayloadType=10`, 4-byte big-endian `uint32` value `2`) before sending the WebSocket close frame.
- Then send the WebSocket close frame and close the connection.

### 5.5 `net.Conn` semantics

The `net.Conn` returned by `DialContext` must meet these requirements:

- Concurrent `Read` calls are safe. `Read` holds a `readMu` mutex for its entire body (S8).
- Concurrent `Write` calls are safe. `Write` holds a separate write mutex.
- Concurrent `Read` and `Write` are safe (the two mutexes are distinct).
- `SetDeadline`, `SetReadDeadline`, and `SetWriteDeadline` store their values under `readMu`. `Read` and `Write` check deadline values under their respective mutexes (S9).
- `Close` is idempotent. A second `Close` returns nil.
- `Read` returns `io.EOF` when the SSM agent sends `DisconnectToPort` or `TerminateSession`.

### 5.6 Fixed error texts

| Condition | Fixed text (CLI and daemon log first line) |
|---|---|
| SSO session ended or renewal failed | `aws sso session expired; run sag credential refresh <dep>` |
| AWS profile not found in `~/.aws/config` (host command only) | `aws profile not found: <profile>` |
| SSM StartSession fails with 403 or 401 | `aws ssm: access denied; check IAM policy for ssm:StartSession on <target>` |
| SSM StartSession fails with other error | `aws ssm: start session failed` |
| ConnectToPortError flag from agent | `aws ssm: agent could not connect to remote host <host>:<port>` |

The full error details go only to the scrubbed daemon log. No AWS credential value or SSO token appears in any error text.

---

## 6. Credentials

### 6.1 SSO token secret

The Podman secret `sag-dep-<dep>.sso` holds one JSON document per `aws-ssm` dependency. The daemon treats this secret as the credential source. It never reads `~/.aws/config` or `~/.aws/sso/cache` from inside the container.

Fields of the JSON document:

| Field | Source |
|---|---|
| `accessToken` | Cached SSO token file |
| `expiresAt` | Cached SSO token file (RFC 3339) |
| `refreshToken` | Cached SSO token file (may be absent for legacy SSO) |
| `clientId` | Cached SSO token file (OIDC client registration) |
| `clientSecret` | Cached SSO token file (OIDC client registration) |
| `registrationExpiresAt` | Cached SSO token file (RFC 3339; may be absent) |
| `region` | Cached SSO token file (the SSO OIDC region) |
| `startUrl` | Cached SSO token file |
| `accountId` | Profile field `sso_account_id` from `~/.aws/config` |
| `roleName` | Profile field `sso_role_name` from `~/.aws/config` |

### 6.2 `sag credential refresh <dep>` (host command)

This command refreshes or creates the Podman secret `sag-dep-<dep>.sso`. The operator runs it on the host before starting SAG and again when `sag logs daemon` shows `aws sso session expired`.

Steps:

1. Read `sag.yaml`. Fail with exit 1 and `dependency <dep>: not found` when `<dep>` is absent or not `kind: aws-ssm`.
2. Read the named profile from `~/.aws/config`. Read `sso_session` or the legacy `sso_start_url`, `sso_region`, `sso_account_id`, and `sso_role_name`.
   - Fail with exit 1 and `aws profile not found: <profile>` when the profile is absent.
3. Locate the matching cached token file in `~/.aws/sso/cache`. Check whether `accessToken` is present and `expiresAt` is in the future.
   - When the token is absent or expired: open `/dev/tty`. Exit 3 with `refuse aws sso login needs a terminal; run sag credential refresh <dep> on a terminal` when `/dev/tty` cannot be opened.
   - When a terminal is available: run `aws sso login --profile <profile>` on the host terminal. Wait for it to exit 0. Fail with exit 1 on a non-zero exit from `aws sso login`.
   - Re-read the cached token file after `aws sso login`.
4. Build the JSON document from the token fields and the profile fields (section 6.1).
5. Write or replace the Podman secret `sag-dep-<dep>.sso` (`uid=65532`, `mode=0400`).
   Print `ok dependency <dep> secret sag-dep-<dep>.sso`.
6. Restart SAG. Print `ok sag restart`.

The secret value never appears in any output line. Exit 0 on success.

`sag credential create <dep> --kind aws-ssm` runs the refresh flow (steps 2–6) after writing `dependencies.<dep>` to `sag.yaml` (section 7.1).

### 6.3 Daemon credential model

At daemon start, the daemon loads `sag-dep-<dep>.sso` and registers these exact string values with the scrubber (PRD 10.2):

- `accessToken`
- `refreshToken` (if present)
- `clientSecret` (if present)

The daemon builds an in-memory bearer token provider per dependency. The provider:

- Uses `accessToken` directly when it does not expire within the next 5 minutes.
- When `accessToken` expires within 5 minutes and `refreshToken` is present and `registrationExpiresAt` is in the future: calls SSO OIDC `CreateToken` with `grant_type=refresh_token`, `clientId`, `clientSecret`, and `refreshToken`. Stores the new access token (and new refresh token if returned) in memory only. Registers each new token value with the scrubber immediately.
- When renewal fails because the SSO session has ended: marks the dependency unavailable with `dep_event=start_failed` and the fixed text from section 5.6.

Role credentials come from SSO `GetRoleCredentials` using the bearer token, `accountId`, `roleName`, and `region` from the secret. The daemon caches role credentials in memory until their expiry. When they expire, the next `DialContext` call calls `GetRoleCredentials` again.

The daemon registers these exact string values with the scrubber at the time each value is obtained:

- `accessKeyId`, `secretAccessKey`, and `sessionToken` from each `GetRoleCredentials` response.

### 6.4 Container secret mount

The Quadlet (`deploy/sag.container`) adds this line for each `aws-ssm` dependency:

```ini
Secret=sag-dep-<dep>.sso,type=mount,uid=65532,mode=0400
```

`sag service start` adds the equivalent `--secret sag-dep-<dep>.sso,type=mount,uid=65532,mode=0400` for each `aws-ssm` dependency.

These additions apply only when `sag.yaml` has at least one dependency with `kind: aws-ssm`. When no such dependency exists, neither the Quadlet nor `sag service start` adds any secret mount for dependencies.

### 6.5 Scrubbing (exact-value)

The daemon registers these exact string values with the scrubber at the time each value is obtained. All registration is exact-value. No pattern-based rule applies.

| Value | Obtained at |
|---|---|
| `accessToken` from the secret | Daemon start (section 6.3) |
| `refreshToken` from the secret | Daemon start (section 6.3) |
| `clientSecret` from the secret | Daemon start (section 6.3) |
| New `accessToken` from `CreateToken` | Each renewal (section 6.3) |
| New `refreshToken` from `CreateToken` | Each renewal (section 6.3) |
| `accessKeyId` from `GetRoleCredentials` | Each role credential fetch (section 6.3) |
| `secretAccessKey` from `GetRoleCredentials` | Each role credential fetch (section 6.3) |
| `sessionToken` from `GetRoleCredentials` | Each role credential fetch (section 6.3) |
| `TokenValue` from `StartSession` | Each `DialContext` call (section 5.3) |
| `token=` query parameter value from `StreamUrl` | Each `DialContext` call (section 5.3) |

---

## 7. CLI

### 7.1 Create an `aws-ssm` dependency

```
sag credential create <name> --kind aws-ssm \
  --target <instance-id> \
  --region <region> \
  --profile <profile> \
  [--document <document>] \
  [--accept-failed-check]
```

`<name>` follows `^[a-z][a-z0-9-]{0,62}$`.

Steps:

1. Verify that `<name>` does not already exist in `dependencies` of `sag.yaml`. Fail with exit 1 and `dependency <name>: already exists` on conflict.
2. Verify that the profile `<profile>` exists in `~/.aws/config`. Fail with exit 1 and `aws profile not found: <profile>` on a missing profile.
3. Call `ssm:GetRoleCredentials` for `accountId` and `roleName` from the profile using the cached SSO access token. This verifies that the access token is valid and that the role exists. On failure: exit 1 with the fixed text from section 5.6, unless `--accept-failed-check` is set, in which case print `warn credential check skipped` and continue.
4. Write `dependencies.<name>` to `sag.yaml` with `kind`, `target`, `region`, `profile`, and optionally `document`.
5. Run the refresh flow of section 6.2 (steps 2–6): read the SSO token, write `sag-dep-<name>.sso`, restart SAG.

### 7.2 `sag credential refresh <dep>`

Described fully in section 6.2. This command is also available independently of `credential create`. The operator uses it to refresh the Podman secret after `aws sso login` on the host, without recreating the dependency entry in `sag.yaml`.

Output lines follow the devx format `<status> <item> <detail>` (PRD-devx 1.3).

### 7.3 Link a resource to a dependency

```
sag credential create <db> --kind postgres --via <dep-name> ...
```

`--via <dep-name>` sets `via: [<dep-name>]` on the resource in `sag.yaml`. The dependency `<dep-name>` must already exist in `dependencies`. When it does not exist: fail with exit 1 and `dependency <dep-name>: not found`. `sag config check` runs after the write.

### 7.4 `sag credential delete`

`delete` refuses to delete a dependency when any resource's `via` lists its name. The refusal message names each dependent resource:

```
dependency <name>: in use by resource <resource1>, <resource2>; delete those resources first
```

Exit code: 1.

When the dependency is not in use and deletion proceeds, `delete` also removes the Podman secret `sag-dep-<name>.sso` after removing the dependency entry from `sag.yaml`. The secret removal follows the existing secret-removal path of PRD-devx 7 (record in `delete-pending`, remove, clean up).

### 7.5 `sag resource test` through a dependency

`resource test <name>` tests a resource that has a dependency by opening one real SSM session, connecting to the database through it, running the preflight query, and reporting the result. The command uses the same credential resolution as the daemon. Exit codes follow PRD 13.1.

### 7.6 `sag credential list` and `sag credential inspect` for dependencies

`sag credential list` shows dependencies after the resource blocks. A blank line separates the resources section from the dependencies section. When there are no resources and no dependencies, the command prints `no credentials` and exits 0. When there are no resources but there are dependencies, the command prints only the dependencies section.

The dependencies section header is `dependencies`. Below it, one aligned table (using `text/tabwriter`) lists every dependency with columns: `NAME`, `KIND`, `REGION`, `PROFILE`, `STATE`, `USED-BY`, `SECRET-EXISTS`. The `target` field (the bastion instance ID) is never printed in any output form.

`STATE` comes from `podman exec sag sag dep status --json`. When the container is not running or the call fails, `STATE` is `unknown`, the command writes `warn dep-status unreachable; dependency state unknown` to standard error, and exits 0.

`USED-BY` is a comma-separated list of resource names whose `via` field names this dependency. It is `-` when no resource uses it.

`SECRET-EXISTS` is `true`, `false`, or `-` (null). It reflects whether `sag-dep-<name>.sso` exists in the Podman backend.

`sag credential inspect <dep-name>` prints a dependency block when `<dep-name>` is a dependency and not a resource. The block is a two-column layout: `name:`, `kind:`, `region:`, `profile:`, `state:`, `used_by:`, followed by a blank line and a secrets table with columns `NAME`, `BACKEND`, `EXISTS`, `CREATED`.

`--json` of list: `{"credentials": [<resource object>], "dependencies": [<dep object>]}`. `--json` of inspect of a dependency name: one dependency object. The dependency object has exactly these fields: `name`, `kind`, `region`, `profile`, `state`, `used_by`, `secret`. The `secret` object has fields: `name`, `backend`, `exists`, `created_at`. The `target` field is absent from all JSON output.

### 7.7 Exit codes

The exit codes of PRD 13.1 and PRD-devx 1.3 apply to all dependency commands.

| Code | Meaning |
|---|---|
| 0 | Success. A `warn` line keeps code 0. |
| 1 | Failure. |
| 2 | Usage error. |
| 3 | Refusal: a required answer is absent or a terminal is required. |

---

## 8. Security

### 8.1 Network targets are operator-controlled

The bastion instance ID (`target`), region, and profile come from `sag.yaml`, which is operator-controlled. The tunnel destination host and port come from the dial address, which is derived from the `connection` secret, also operator-controlled. The agent sends only SQL. The agent cannot specify or influence any network target.

### 8.2 IAM scope recommendation

Restrict the IAM identity used by the `<profile>` to the minimum required:

```json
{
  "Effect": "Allow",
  "Action": "ssm:StartSession",
  "Resource": [
    "arn:aws:ec2:<region>:<account>:instance/<target>",
    "arn:aws:ssm:<region>::document/AWS-StartPortForwardingSessionToRemoteHost"
  ],
  "Condition": {
    "StringEquals": {
      "ssm:resourceTag/sag-bastion": "true"
    }
  }
}
```

Apply the tag `sag-bastion=true` to the bastion instance. This policy denies `StartSession` on any other instance and denies all other SSM actions. This recommendation is not enforced by SAG.

### 8.3 Actor T8 (SSO secret)

T8 reads the Podman secret `sag-dep-<dep>.sso` using `podman secret inspect --showsecret`. This gives T8 the SSO access token and role credentials sufficient to call `ssm:StartSession`. This is the same risk class as T8 reading a database credential (PRD R1). T8 cannot inject a different bastion target: the target is in `sag.yaml`, which requires a `sag service start` to take effect.

### 8.4 No write to host `~/.aws` from the container

SAG never writes to `~/.aws/config` or `~/.aws/sso/cache` from inside the container. The daemon holds renewed tokens in memory only. The `sag credential refresh` command runs on the host (not in the container) and reads `~/.aws` on the host.

### 8.5 Residual risks

- **R-dep-1.** The bastion EC2 instance sees the remote host and port on each SSM data-channel open. SAG does not control the bastion's logs.
- **R-dep-2.** T8 reads the Podman secret `sag-dep-<dep>.sso` and obtains the SSO access token and role credentials. Mitigation: use a dedicated IAM identity with the policy of section 8.2 limited to one bastion instance.
- **R-dep-3.** An SSM idle timeout (default 20 minutes) closes a channel that has carried no data. The pgx `MaxConnIdleTime` of 15 minutes reduces but does not eliminate this risk for connections that receive no queries.
- **R-dep-4.** The `StreamUrl` from `StartSession` contains a session token in its query string. The scrubber covers it by exact value (section 6.5). A scrubber registration gap would expose the token in the daemon log.
- **R-dep-5.** The in-memory token renewal path renews without writing a file. After a daemon restart, the token from the Podman secret is used again. If the access token in the secret expired between the last `credential refresh` and the restart, the daemon cannot renew it without a new `sag credential refresh <dep>`.

---

## 9. Acceptance criteria

The PRD text wins over the plan and over the tests. A test that conflicts with this document is wrong.

| ID | Criterion | Environment | Phase |
|---|---|---|---|
| DP-AC1 | `sag config check` returns exit 1 and each exact error text from section 2.3 for: a `via` list with two entries; a `via` on a dependency; an unknown dependency name in `resources.<name>.via`; a missing `target`; a missing `region`; a missing `profile`; an unknown field under `dependencies.<name>`; a dependency name that does not match the name pattern. Use one `sag.yaml` fixture per rule. Assert the exact error string. | unit | A |
| DP-AC2 | Codec golden vectors. Encode one `AgentMessage` of each type (`input_stream_data`, `output_stream_data`, `acknowledge`, `handshake_response`, `handshake_complete`) with known field values and assert the exact byte output against vectors generated by `src/message/messageparser.go` from the official plugin source. Decode the same vectors and assert all fields. Verify that the SHA-256 `PayloadDigest` field matches SHA-256 of the payload bytes for each vector. The committed vectors file records the upstream repository URL and the commit SHA used to generate it. | unit | A |
| DP-AC3 | UUID half-swap. Encode a known UUID (all bytes set to distinct values 0x00..0x0f) in an `AgentMessage.MessageId` field. Decode it. Assert that the decoded UUID equals the input after the half-swap: `bytes[8:16]` come first, then `bytes[0:8]`. | unit | A |
| DP-AC4 | Fake agent B1 conformance. A fake SSM server validates that the first WebSocket message is a **text** frame. Assert that `DialContext` completes handshake when the frame is text. Assert that `DialContext` returns an error or is rejected when any other message type is sent in place of the first message. | integration (fake agent) | A |
| DP-AC5 | Fake agent B2 conformance. A fake SSM server validates that the `open_data_channel` JSON contains non-empty `TokenValue`, `ClientId`, and `ClientVersion` fields. Assert that `DialContext` completes when all three are present. | integration (fake agent) | A |
| DP-AC6 | Fake agent B3 conformance. A fake SSM server sends a `handshake_request`. Assert that the `handshake_response` JSON has `ProcessedClientActions[*].ActionStatus` as an integer (not a string). Assert that the value is `1` for a recognized action and `3` for an unrecognized action. | integration (fake agent) | A |
| DP-AC7 | Fake agent B4 conformance. A fake SSM server sends `handshake_complete`. Assert that the client sends an acknowledge message before sending any `input_stream_data`. The fake server blocks until the ack arrives; `DialContext` must return within 2 seconds of the fake server receiving the ack. | integration (fake agent) | A |
| DP-AC8 | Fake agent B5 conformance. A fake SSM server sends an `output_stream_data` message with `PayloadType=10` and flag value `2` (TerminateSession). Assert that `Read` on the returned `net.Conn` returns `io.EOF`. Assert that the flag payload bytes do not appear in the data delivered to the caller. | integration (fake agent) | A |
| DP-AC9 | Acknowledge fields. A fake SSM server records each received acknowledge message. Send one `output_stream_data` message with a known `MessageId` (all bytes set to distinct values 0x00..0x0f). Assert that the acknowledge has `AcknowledgedMessageId` equal to the half-swap UUID of the sent `MessageId`. Assert that `Flags` equals `3`. | integration (fake agent) | A |
| DP-AC10 | Retransmission. A fake SSM agent receives an `input_stream_data` message but does not send an ack. Assert that the client retransmits the same message (same sequence number, same payload) after the retransmission timeout. Assert that the client stops retransmitting after a matching ack arrives. | integration (fake agent) | A |
| DP-AC11 | Ordered delivery. A fake SSM agent sends three `output_stream_data` messages out of order: sequence numbers 2, 0, 1 with distinct payloads. Assert that `Read` delivers the payloads in sequence order 0, 1, 2 to the caller. | integration (fake agent) | A |
| DP-AC12 | Pause and start publication. A fake SSM agent sends `pause_publication`. Assert that subsequent `Write` calls on the conn block until `start_publication` is received. Assert that `Write` completes promptly after `start_publication`. | integration (fake agent) | A |
| DP-AC13 | WebSocket ping keepalive. A fake SSM server records received WebSocket frames. Open a conn and wait 5 minutes (using a fake clock). Assert that the client sent at least one ping frame within that interval. Assert that the keepalive goroutine stops after `conn.Close`. | integration (fake agent) | A |
| DP-AC14 | Concurrent safety. Open a `net.Conn` from a fake SSM agent. Run concurrent `Read`, `Write`, and `Close` calls from separate goroutines for 2 seconds. Assert no panic. Assert that `go test -race` reports no data race. | integration (fake agent) | A |
| DP-AC15 | Echo through `DialContext`. A fake SSM server completes the handshake and echoes all `input_stream_data` back as `output_stream_data`. `DialContext` returns a `net.Conn`. Write 32 bytes to the conn and read them back with `io.ReadFull`. Assert that the bytes match. Run `goleak.VerifyNone` after `conn.Close`. | integration (fake agent) | A |
| DP-AC16 | PostgreSQL query through fake SSM agent to real PostgreSQL container. Configure an `aws-ssm` dependency with a fake session starter that returns a WebSocket URL served by the fake agent. The fake agent relays TCP to a real PostgreSQL container. Run `SELECT 1` on the resource. Assert the result is `1`. Run `goleak.VerifyNone` after the pool closes. | e2e (Podman) | A |
| DP-AC17 | Start order. With one dependency and one dependent resource, record daemon log events. Assert that `dep_event=ready` appears before the first `resource open` log line. | integration (fake agent) | A |
| DP-AC18 | Stop order. With one dependency and one dependent resource, stop the daemon. Assert that `resource.Close` log line appears before `dep_event=stop` in the daemon log. Run `goleak.VerifyNone` after daemon stop. | integration (fake agent) | A |
| DP-AC19 | Reconnect after agent drops channel. Using a fake SSM agent that supports reconnect, close the WebSocket connection after `DialContext` returns. Assert that the resource returns `resource_unavailable` on the next tool call. Assert that the daemon reconnects (observe `dep_event=ready` in the log) within the backoff bound (at most 1 s + jitter for the first attempt). Assert that a subsequent `SELECT 1` returns `1`. Run `goleak.VerifyNone` after reconnect. | integration (fake agent) | A |
| DP-AC20 | Partial availability. Configure two dependencies and two resources, one resource per dependency. Drop the WebSocket connection of one dependency. Assert that the resource linked to that dependency returns `resource_unavailable`. Assert that the other resource continues to serve `SELECT 1` correctly. | integration (fake agent) | A |
| DP-AC21 | Expired SSO token text. Inject a bearer token provider that returns an authorization error from `GetRoleCredentials` with no valid refresh path. Call `Start`. Assert that `Start` returns the fixed text `aws sso session expired; run sag credential refresh <dep>`. Assert that no raw AWS SDK error text appears in the message. | unit | A |
| DP-AC22 | Missing profile text. Set a profile name that does not exist in a test `~/.aws/config`. Call `sag credential create <dep> --kind aws-ssm --profile <profile>`. Assert exit 1 and output `aws profile not found: <profile>`. | unit | A |
| DP-AC23 | `Close` sends `TerminateSession`. A fake SSM server records all received messages. Call `conn.Close()`. Assert that the last binary message before the WebSocket close frame has `PayloadType=10` and a 4-byte payload with big-endian value `2`. The fake server reports the agent version as greater than `"2.3.722.0"` in the `handshake_request`. | integration (fake agent) | A |
| DP-AC24 | SHA-256 digest validation on receive. Send a fake `output_stream_data` message where the `PayloadDigest` field does not match SHA-256 of the payload. Assert that `Read` returns a non-nil error. | unit | A |
| DP-AC25 | `credential delete` refusal and secret removal. Create a dependency `dep-a` and a resource `orders` with `via: [dep-a]`. Run `sag credential delete dep-a`. Assert exit 1 and that the output contains `in use by resource orders`. Assert that the secret `sag-dep-dep-a.sso` still exists. Delete `orders` first. Run `sag credential delete dep-a` again. Assert exit 0. Assert that `sag-dep-dep-a.sso` no longer exists. | unit | A |
| DP-AC26 | Secret mount in Quadlet and `sag service start`. Configure `sag.yaml` with one `aws-ssm` dependency named `bastion`. Parse the Quadlet output of the builder and the `podman run` arguments of `sag service start`. Assert that each contains `sag-dep-bastion.sso,type=mount,uid=65532,mode=0400`. Configure `sag.yaml` with no `aws-ssm` dependency. Assert that neither output contains `sag-dep`. | unit | A |
| DP-AC27 | `credential refresh` happy path and exit 3 without terminal. Run `sag credential refresh <dep>` with a test home `~/.aws` (fixture config + fixture cache with a valid non-expired access token). Assert exit 0, output line `ok dependency <dep> secret sag-dep-<dep>.sso`, and that the secret value does not appear in stdout or stderr. Run the same command with a fixture where the access token is expired and standard input redirected to `/dev/null` (no terminal). Assert exit 3. | unit | A |
| DP-AC28 | In-memory token renewal. Provide a fake SSO OIDC server and a fake SSO portal server via `httptest.NewServer`, injected through the AWS SDK service endpoint options. The secret has an expired `accessToken` and a valid `refreshToken` with a future `registrationExpiresAt`. Call `Start`. Assert that `Start` calls `CreateToken` on the fake OIDC server and then calls `GetRoleCredentials` on the fake SSO portal with the new token. Assert exit 0 on `Start`. Assert that no file is written (run with a read-only temp directory as home). When the fake OIDC server returns an authorization error: assert that `Start` returns the fixed text `aws sso session expired; run sag credential refresh <dep>`. | unit | A |
| DP-AC29 | e2e in a real container. Start a container from the product image at UID 65532 with the secret `sag-dep-bastion.sso` mounted at `/run/secrets/sag-dep-bastion.sso`. Inject a fake SSO portal (httptest), a fake SSO OIDC server (httptest), and a fake SSM agent (httptest) reachable from the container through `host.containers.internal`. The fake SSM agent relays TCP to a real PostgreSQL container on the same Podman network. Assert that the daemon reads the secret, resolves credentials through the fake servers, opens an SSM session through the fake agent, and returns `1` from `SELECT 1` on the MCP tool. | e2e (Podman) | A |
| DP-AC30 | pgx `MaxConnIdleTime`. Open a pgx pool for a resource with an `aws-ssm` dependency. Assert that `pgxpool.Config.MaxConnIdleTime` equals 15 minutes. Open a pgx pool for a resource with no dependency. Assert that `MaxConnIdleTime` is not set to 15 minutes by the dependency code. | unit | A |
| DP-AC31 | `credential create --kind postgres --via <dep>` writes `via`. Run `sag credential create orders --kind postgres --via prod-bastion ...` where `prod-bastion` exists in `sag.yaml`. Assert exit 0 and that `resources.orders.via` equals `[prod-bastion]` in `sag.yaml`. Run `sag credential create orders2 --kind postgres --via unknown ...` where `unknown` does not exist. Assert exit 1 and that the output contains `dependency unknown: not found`. | unit | A |
| DP-AC32 | Real AWS dogfood. Configure the `aws-ssm` dependency with a real bastion instance and a real PostgreSQL database. Run `sag credential refresh <dep>`. Assert exit 0. Run `sag resource test <name>`. Assert exit 0 and no errors. Run `SELECT 1` through the MCP tool. Assert the result is `1`. **This criterion is dogfood by Ulrich. It is not part of the CI gate.** | dogfood (real AWS) | manual |
| DP-AC33 | Basic port forwarding mode. The fake SSM agent applies the real agent rule: a handshake `ClientVersion` of `1.1.70` or later selects smux port forwarding, and the fake agent then does not relay raw data. Assert that the `ClientVersion` in `open_data_channel` and in `handshake_response` selects basic port forwarding. Assert that bytes written to the dialed connection reach the fake agent relay and that the reply returns. | integration (fake agent) | A |
| DP-AC34 | Handshake sequence numbers. The fake SSM agent numbers `handshake_request` 0 and `handshake_complete` 1, so that its first data message is 2. It relays an incoming `input_stream_data` message only when the sequence number is the next expected number, and the `handshake_response` takes the first number. Assert that bytes written to the dialed connection reach the fake agent relay and that the reply returns. | integration (fake agent) | A |
| DP-AC35 | Message identity. Write three payloads to a connection dialed through the fake SSM agent. Assert that each `input_stream_data` message that the agent receives has a non-zero `MessageId` and that no two messages share a `MessageId`. Assert that `ClientId` in `open_data_channel` is a version 4 UUID. | integration (fake agent) | A |
| DP-AC36 | Repeated handshake request. The fake SSM agent sends `handshake_request` twice with the same sequence number, and it stops processing messages after a second `handshake_response`. Assert that bytes written to the dialed connection reach the fake agent relay and that the reply returns. Close the connection after one write. Assert that the `TerminateSession` flag takes the sequence number after the data message. | integration (fake agent) | A |
| DP-AC37 | `resource test` dependency credentials. Configure a resource with `via` an `aws-ssm` dependency, and do not provide the secret `sag-dep-<dep>.sso`. Run the resource load that `sag resource test` uses. Assert that the error names `sag-dep-<dep>.sso`. Build the dependency configuration from a secret and an encrypted token store that holds a newer token for the same identity. Assert that the configuration carries the newer token, and that the scrubber redacts the access token. | unit | A |

---

## 10. Decisions made in this PRD

| ID | Decision | Assumption |
|---|---|---|
| P-D1 | The daemon reads SSO credentials from the Podman secret `sag-dep-<dep>.sso`, not from bind-mounted host files. `sag credential refresh <dep>` writes the secret on the host. This replaces D-dep-14. | D-dep-15 (devx-decisions.md): on macOS rootless Podman, a 0600 host file bind-mounted read-only appears as owner UID 0 in the container, and UID 65532 gets Permission denied. Bind mounts are not usable for this credential model. |
| P-D2 | `sag credential create <name> --kind aws-ssm` is the CLI command to create a dependency entry. It follows the same pattern as resource credential creation. No new top-level command is introduced. | Consistent with existing `credential create` surface and PRD-devx 1.1. |
| P-D3 | `Start` for the `aws-ssm` kind does not open an SSM session. It calls `GetRoleCredentials` to verify credentials and caches the result in memory. Each `DialContext` opens one session. | Opening a session at `Start` would create a persistent session not connected to any database connection. Per D-dep-13, one session per `DialContext` is the design. |
| P-D4 | The pgx `MaxConnIdleTime` for a resource with a dependency is 15 minutes. This value is not configurable in this version. | The SSM idle timeout default is 20 minutes. 15 minutes keeps idle connections below the threshold. |
| P-D5 | `credential create --kind aws-ssm` runs `GetRoleCredentials` as the credential check. `StartSession` is not called at create time. | `GetRoleCredentials` validates the SSO access token and the role without creating an SSM session. `DescribeInstanceInformation` is an alternative but requires SSM read permissions that the minimal IAM policy of section 8.2 does not grant. |
