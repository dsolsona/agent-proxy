# One daemon and shared secrets implementation plan

> Worker handoff for the [delivery plan](../../roadmap.md), based on merged
> main `4e3c362`. Follow the checkboxes in order using the executing-plans
> skill if installed. Keep working from this document if guest skills are absent.

**Goal** — An operator runs `agent-proxy serve -config config.yaml` once.
One foreground process serves any combination of HTTP, gcloud, Kubernetes,
PostgreSQL, MCP and GitHub. It resolves credentials on the trusted host.
The agent continues using the existing clients without access to that file.

**Architecture** — Keep dedicated sockets and per-protocol authorization.
Replace the single handler selection in `cmd/agent-proxy/main.go` with a
supervisor owning all listeners and cleanup. Normalize YAML into independent
mode configurations. Reuse the GitHub providers for all daemon secrets.

**Stack** — Go 1.27.1, standard library, existing yaml.v3 and pgx. Keep
`agent-proxy` as the daemon and `ap` as the client. No child proxy processes,
background fork, new service manager, admin API, hot reload, VM changes or
policy engine. Restart to change policy. One daemon serves one trust boundary.

## Configuration contract

Use version 2 for the combined format. The six existing mode names become
optional top-level sections, at most one of each. Each present section has
its own `listen` and `peer`. There is one global `worker` audit label.
Omit a section to disable it. This is the proposed minimal example for
`examples/combined.yaml`. It must pass offline validation without any files.

```yaml
version: 2
worker: coding
http:
  listen: 127.0.0.1:3128
  peer: 127.0.0.1
  mode: allowlist
  ports: [443]
  allow: [example.com]
postgres:
  listen: 127.0.0.1:3132
  peer: 127.0.0.1
  control: {file: .local/control}
  password: {file: .local/client-password}
  first: 15432
  last: 15439
  resources:
    staging:
      server: 127.0.0.1:5432
      ca: .local/postgres.pem
      role: reader
      database: app
      secret: {env: STAGING_PASSWORD}
github:
  listen: 127.0.0.1:3134
  peer: 127.0.0.1
  cert: .local/github-server.pem
  key: {file: .local/github-server.key}
  client_token: {file: .local/github-client}
  app_id: 123456
  installation_id: 789012
  private_key: {keyring: {service: agent-proxy, account: github-app}}
  repositories: [dsolsona/agent-proxy]
  permissions: {contents: write, pull_requests: write, issues: read}
```

Keep v1 inputs working through the same runtime, including relative paths
from the working directory, old PostgreSQL `secret` paths and `env` fields.
Do not accept mixed schemas. Keep the six v1 examples as regression cases.
`check` validates without reading secrets, launching helpers, dialing or
binding. `kubeconfig` selects the kube section only, fails if absent and
does no other initialization. Never send the combined file to a client.

### One source format

Use exactly one of these existing provider shapes per secret in v2.

```yaml
file: .local/upstream
---
env: STAGING_PASSWORD
---
keyring: {service: agent-proxy, account: staging}
---
aws_secrets_manager: {secret_id: staging/db, region: eu-west-1}
---
gcp_secret_manager: {project: example-dev, secret: staging-db, version: latest}
```

These are independent snippets. Inline secret values, arbitrary commands
and interpolation are out of scope. Public certificates, CAs and pinned
client certificates remain file paths. Preserve `cloud.refresh` as the
existing absolute executable alternative to `cloud.token` exclusively.

| Consumer | Secret fields | Resolve when |
| --- | --- | --- |
| GitHub | `private_key` | Initial grant check and each installation refresh |
| PostgreSQL | `resources.*.secret` | After local authentication on each new session |
| Cloud and Kubernetes | `token` | Each authorized request, preserving rotation |
| Cloud, GitHub, Kubernetes | TLS `key` | Startup, paired with the configured certificate |
| Local authentication | `cloud.password`, `github.client_token`, `mcp.token`, `postgres.control` and `postgres.password` | Startup, retain existing format and distinctness checks |

No general secret cache. Keep the existing GitHub installation token cache.
Document per-request subprocess costs and recommend files for frequently
read tokens. A provider lookup failure fails that request or session.
A required startup lookup failure prevents the entire daemon from serving.
Never fall back to another provider or an ambient credential.

## Review focus

1. A valid first section must never serve while a later section fails startup.
2. A dormant PostgreSQL resource can collide with a live listener.
3. A local client secret must never double as a host credential.
4. Disconnects must release CONNECT tunnels, upgraded streams and database sessions.
5. A provider error, malformed YAML or partial subprocess output must not leak secret material.

## Execution

Read `AGENTS.md` and the linked roadmap. Start with `git status -sb`,
`git log -5 --oneline` and `make check`. Follow the repo's Go guidance.
For each numbered task write the named regression first, run it to confirm
the failure, implement the slice and rerun its tests. Before each local
milestone commit run `make check` and `git diff --check`, update
`docs/progress.md` with evidence and remaining gaps, then stage only the
relevant files. Leave a runnable tree at every commit.

### 1. Generalize the GitHub resolver

- [ ] In `internal/secrets/provider_test.go` and `key_test.go` add
  `TestResolve` for file, environment and three fake executables. Exercise
  empty and missing results, 65,536 versus 65,537 bytes, timeout, canceled
  caller, partial output plus nonzero exit and a sentinel on stderr.
  Assert errors contain no sentinel or provider output.
- [ ] Move source validation from `internal/config/github.go` to
  `internal/config/secret.go` as `config.SecretSource`. Preserve the GitHub
  YAML tags and validation rules. Replace the RSA-specific provider return
  type in `internal/secrets/provider.go` with bounded bytes. Expose
  `secrets.Resolve(context.Context, config.SecretSource) ([]byte, error)`.
  Keep `secrets.Key` as the RSA consumer in `key.go`.
- [ ] Keep fixed executable lookup, filtered environment, no shell, 10s
  timeout, bounded stdout, discarded stderr and cancellation. Decide text
  parsing at the consumer. Strip only known helper output framing, preserve
  password spaces and PEM line breaks. Test AWS missing SecretString versus
  a real string, including a literal "None". Use structured output where
  needed to avoid ambiguous CLI sentinels. Preserve v1 parsing behavior.
- [ ] Run `go test -race ./internal/{config,secrets,githubapp}`. Commit
  the shared resolver with existing GitHub tests passing.

### 2. Route daemon credentials through the resolver

- [ ] Add `TestSecretRotation` in the relevant consumer tests. Change a
  disposable token/password between requests. Verify updated credentials,
  denial before lookup, unavailable provider, recovery and zero unauthorized
  upstream calls. Exercise malformed PEM and wrong TLS key pairs.
- [ ] Normalize v1 sources into the shared representation in `internal/config`.
  Update `internal/database/{control,session}.go`, `internal/cloud/cloud.go`,
  `internal/kube/{kube,tls}.go`, `internal/mcp/gateway.go`,
  `internal/githubapp/gateway.go` and `internal/intercept/connect.go` per
  the table. Separate password validation from file reading. Use
  `tls.X509KeyPair` with resolved key bytes. Keep current peer checks,
  certificate pinning, token handling and GitHub grant validation intact.
- [ ] Pass startup or request contexts into lookups. Bound the existing
  cloud helper output too. Reject empty credentials and invalid bearer
  header bytes. Keep the PostgreSQL `PG` environment prefix restriction.
  Never stage provider results in temporary files, logs or client settings.
- [ ] Run `go test -race ./internal/...` and commit the v1-compatible
  consumer migration. V2 exposes the additional choices in task 4.

### 3. Give one process ownership of every listener

- [ ] Create `internal/gateway/server_test.go`. In `TestStartupRollback`
  occupy the last address, then fail a late constructor separately.
  Require an error, no handled request, no ready event and immediate
  rebinding of earlier addresses including always-on database ports.
  In `TestShutdown` exercise cancellation during startup, an unexpected
  serve failure, an active tunnel, an upgraded stream and repeated cleanup.
- [ ] Create `internal/gateway/server.go` with
  `Run(ctx context.Context, modes []config.Config, log *slog.Logger) error`.
  Start with a slice containing the single normalized v1 mode. Move server
  defaults and handler construction out of `cmd/agent-proxy/main.go`.
  Give every server its own handler, exact peer check, logger with mode
  and worker, timeouts and redacted errors. Preserve kube mTLS via
  `ServeTLS` on its prebound listener. Keep ordinary HTTP, cloud and
  GitHub CONNECT handlers separate.
- [ ] Build in stable order. Prepare credentials and handlers, reserve all
  required sockets, then start serving and emit one ready event. Split
  `internal/database/control.go` preparation from accepting connections.
  Today `database.New` immediately opens always-on ports. Include those
  sockets in rollback. Keep on-demand ports unbound until `ap connect`.
- [ ] Install one SIGINT/SIGTERM context before preparation. Connect
  `internal/githubapp/{gateway,tokens}.go` refresh ownership to the
  daemon lifetime while preserving independent client cancellation.
  An unexpected serve error cancels the group and exits nonzero. An
  individual request failure leaves other modes usable.
- [ ] On stop, cease accepting, cancel work, close database managers and
  track upgraded or hijacked connections explicitly. Cover
  `internal/proxy/proxy.go`, `internal/intercept/connect.go` and kube
  upgrades. Allow up to five seconds total for graceful HTTP shutdown,
  then force-close remaining connections. Wait for owned goroutines.
  Test clean signal exit and immediate restart on the same addresses.
- [ ] Run `go test -race -count=5 ./internal/gateway ./internal/database`
  and commit the supervisor with the existing CLI still serving v1.

### 4. Accept one strict combined document

- [ ] Create `internal/config/daemon_test.go` with `TestReadDaemon` for
  the above example, all six modes, each v1 example and invalid inputs.
  Reject extra documents, duplicate or unknown fields at any depth, null
  sections, zero modes, mixed versions, ambiguous sources, non-loopback
  authenticated listeners and a reserved `PG` variable. Assert malformed
  input diagnostics omit a secret sentinel.
- [ ] Implement `config.ReadDaemon(io.Reader) ([]Config, error)` in
  `internal/config/daemon.go`. Decode the version then strictly decode
  the chosen schema with known fields enabled. Factor validation from
  `internal/config/config.go` so both versions use one set of mode rules.
  Keep `config.Read` for existing single-mode callers if needed.
  Preserve explicit IPv4 addresses and nonzero ports. Return modes in a
  stable order. Update `cmd/agent-proxy/main.go` for all three commands.
- [ ] Add `TestCombinedConflicts`. After deterministic PostgreSQL port
  assignment in `internal/config/postgres.go`, reject duplicate endpoints
  across modes, including every assigned data port even when idle.
  Reject a kube, MCP or PostgreSQL upstream pointing at a daemon endpoint.
  Compare address and port together. Reject identical source references
  shared across local authentication roles or between client material and
  upstream credentials or private keys. Normalize file paths for comparison.
  Do not fetch lazy credentials to compare their values. Document that
  different references may still point to the same secret.
- [ ] Add `examples/combined.yaml` from the contract. Test `check` with
  absent files, no helpers and busy ports. Test `kubeconfig` on a combined
  file with unavailable GitHub credentials. Verify the kube endpoint and
  absence of tokens and unrelated fields. Run
  `go test -race ./internal/config ./cmd/agent-proxy` and
  `bin/agent-proxy check -config examples/combined.yaml` after rebuilding.
  Commit the combined configuration, example and migration instructions.

### 5. Prove the workflow and document the release

- [ ] Add `TestCombinedProcess` in `cmd/agent-proxy/main_test.go`.
  Start one real subprocess with a temporary v2 config, ephemeral test
  addresses, HTTP, MCP and PostgreSQL control. Prove HTTP policy denial,
  a successful authorized MCP tools listing against a fake backend and
  `ap connect`, `ap connections` and `ap disconnect` on the same process.
  Try a valid token on the wrong listener. Require denial. Kill via
  SIGTERM with a listener active, wait for exit and rebind every address.
  Use readiness synchronization and deadlines, no fixed sleeps.
- [ ] In `internal/gateway/server_test.go` run all six handlers together
  with disposable CAs and fake GitHub grant transport. Verify per-listener
  policy, mTLS and CONNECT authentication cannot bleed across handlers.
  Keep any test dependencies internal. Never add a production switch to
  skip grant checks, DNS validation or TLS verification.
- [ ] Update `README.md`, `docs/README.md`, six mode guides,
  `docs/development.md` and `AGENTS.md`. Show one invocation and a
  migration from two v1 files, local client provisioning, restart and
  failure behavior, rotation timing and resolution costs. Keep client
  skills independent of host configuration. Reconcile the roadmap and
  progress notes. Commit the acceptance checks and docs.
- [ ] Run the final suite below sequentially. Record exact tool versions,
  failures, retries, cleanup and unverified integrations. Install missing
  fixture tools such as `gh` or `socat` inside the disposable guest only.
  If one fixture is blocked, continue the others. Never use real secrets.

```sh
make check
go test -race -count=1 -timeout 45s ./...
make test-github
make test-cloud
make test-kube
(umask 022 && make test-postgres)
make test-mcp
git diff --check
git status -sb
```

Finish with local commits on the task branch, a clean worktree and an
explicit report of what passed. Skip public smoke and live providers.
No push, PR or host changes are authorized by this plan.
