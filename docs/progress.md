# Development handoff

Baseline 522c14a on codex/agent-proxy was clean. Prior HTTP/HTTPS curl smoke
passed on the laptop (009abf3). Worker baseline make check, docker info
(29.10.2), go version (1.27.5), isolated gcloud version (595.0.0), kubectl
version --client (1.37.4), kind version (0.33.0), psql --version (16.16)
and pinned Go guidelines ran. Docker pulled postgres:16 and kind created
ap-test with a Ready node. No laptop integration required.

## Cloud

make check, git diff --check and make test-cloud passed. Stock Compute instances
list, Storage buckets list and services vpc-peerings list --network=test parsed
local fixtures via one listener. Observed compute, storage, cloudresourcemanager
and servicenetworking under googleapis.com. Race tests cover 2 MiB response,
host helper rotation/failure, synthetic bearer replacement, redaction, service,
SNI, authority, query credentials and redirect denials. No live IAM, real token
refresh or public upstream tested. See README for transport and isolation limits.

## Kubernetes

kubectl --kubeconfig /tmp/ap-kind get nodes showed Ready. Removed ap-test.
make test-kube passed on a fresh Docker kind v1.37.0 cluster with discovery,
pod list, watch events, API logs, WebSocket etcd --version exec and forbidden
secret reads under the configured service account despite caller impersonation.
An overlapping trial collided on 3131 and CoreDNS readiness delayed cleanup.
The script now varies the port, checks the process and uses an already running
static pod. make check and git diff --check passed. No external cluster tested.

## PostgreSQL

make check, git diff --check and make test-postgres passed. Stock psql 16
against Docker postgres:16 returned reader|t from current_user and pg_stat_ssl.
Missing then restored secret, bad CA, local password, unassigned resource,
invalid control token, startup options, role mismatch and SET ROLE denials
were exercised. Disconnect cut a sleeping psql session. SIGTERM closed the
reopened port. Race tests check concurrent idempotence, fixed and dynamic
allocation, ambiguous disconnect, expiry after socket close and always-on.
pgx handles negotiation and authentication. Local secrets require trusted
loopback. No query cancellation or live secret provider verified.

## MCP

make check, git diff --check and make test-mcp passed. Python mcp 1.26.0 in
guest Docker initialized, listed and called two namespaced lookup tools against
two local FastMCP servers. Private and unknown-server calls failed. Go race
tests cover pagination both ways, duplicate JSON keys, missing credentials,
repeated cursors, removed tools and denied methods. The SDK emitted a Pydantic
lifespan warning without failing. Stateless JSON subset only.

## Final worker verification

The complete sequence below passed again after adding a trusted-issuer,
wrong-hostname cloud TLS test. An uncached
`go test -race -count=1 -timeout 45s ./...` also passed including ordinary
HTTP forwarding, CONNECT relay and denial tests. No worker public curl smoke.
`docker ps -a`, `kind get clusters` and `ps -C agent-proxy` showed no remaining
containers, clusters or gateway processes. Docker build caches remain local.

## Review fixes — PostgreSQL

Baseline b23ac95 passed make check. The new checks first failed on missing
port reservations, invalid env names and dropped startup settings. The checker
now assigns stable ports for an unchanged policy and rejects PG-prefixed
secret names. make check, git diff --check and make test-postgres passed
with file and environment secrets, LATIN1 and application name propagation,
unsupported encoding denial, and stale reconnect denial. The fixture uses
tmpfs and removes its own container. The three pre-existing dangling volumes
were unchanged and ownership is unverified.

## Review fixes — cloud and conditional responses

The initial regression tests accepted missing and wrong proxy passwords and
returned 403 (cloud) or 502 (Kubernetes) for 304. make check, git diff --check
and make test-cloud passed after requiring a separate CONNECT password and
preserving 304 with ETag on both paths. All three stock commands used the
local SDK proxy settings. Rotate the new password per listener. No public
upstream exercised.

## Review fixes — Kubernetes

The original generated kubeconfig failed the new HTTPS and file reference
assertions. make test-kube passed with an assigned client certificate on
kind, rejecting missing and unrelated certificates. Discovery, watch, logs,
exec and the RBAC denial passed. HOME and XDG_CACHE_HOME are now disposable,
including for admin and watch commands. make check and git diff --check passed.
Existing cloud and Kubernetes configs require the new local credentials.
See README for provisioning and rotation. No private keys are embedded.

## Operator documentation and client skill

The [operator guide](README.md) covers all six modes.
[Agent setup](agents.md) installs the optional shared client skill. The
documentation branch passed make check, local link and shell syntax checks,
certificate generation, skill validation and both installs in a temporary
home. Native skill discovery in fresh Codex and Claude Code sessions remains
unverified. Try the listener-listing prompt in the agent guide with an
assigned control token.

## Previous worker verification sequence

Repeat the standalone acceptance suite from the repository root with guest Docker
and the CLI versions above. Run sequentially to avoid port collisions.

```sh
make check && make test-cloud && make test-kube && make test-postgres && make test-mcp
git diff --check && git status -sb
```

Local priority checks complete. No live accounts, external clusters, paid
services or laptop changes. Do not run make smoke for local-only work because
it contacts example.com. Future live cloud validation needs explicit permission
and an isolated least-privilege identity. Publication of the GitHub feature branch and PR only is authorized.

## GitHub A — client discovery

Started at origin/main 2883b45 including bd5ef4d and f245a45. Baseline make
check and pinned guidelines ran on Go 1.27.5. The missing test-github target
failed first. make test-github now packages Git 2.43.0 and gh 2.45.0 with
local libraries in an unprivileged offline Linux container. Without launchers
the write and API commands fail. make check and git diff --check passed.

A disposable TLS CONNECT probe with HTTPS_PROXY, SSL_CERT_FILE and placeholder
GH_TOKEN saw GET api.github.com /repos/{owner}/{repo} and POST /graphql for
IssueList, IssueByNumber, PullRequestList and PullRequestByNumber. Explicit
PR creation used RepositoryInfo (including parent and default branch),
PullRequestForBranch and PullRequestCreate. No viewer lookup. Documents
recorded without variables. The probe was for discovery only. Full Git CGI,
authenticated denials and write assertions follow with the gateway.
Next run go test ./internal/config ./internal/secrets.

## GitHub B — offline policy and RSA files

The example initially failed with unknown github and the key test lacked
Key. go test ./internal/config ./internal/secrets, make check and git diff
--check passed with absent example credentials, negative policy tests and
generated PKCS#1 and PKCS#8 keys. Require RSA >=2048 bits. Provider references
validate offline but helpers and serve fail closed pending implementation.
Next run go test -race ./internal/githubapp for grant validation.

## GitHub C — installation grants

The new token test failed before tokens existed. go test -race
./internal/githubapp, make check and git diff --check passed. The fake checks
RS256, timestamps, issuer, short names, explicit grants and candidate auth.
Verified one concurrent mint, renewal, invalidation, failed refresh backoff,
identity remap, owner, permission and expiry denials. Pin numeric and node
IDs from installation metadata. Startup wiring and live validation remain.
Next run go test -race ./internal/cloud ./internal/githubapp ./cmd/ap.

## GitHub D — interception and launchers

Both fake children initially exited 2. go test -race ./internal/cloud
./internal/githubapp ./cmd/ap, make test-cloud, make check and git diff
--check passed. Shared password authentication, TLS/SNI handshake and public
IPv4 dialing. Verified startup against injected TLS installation endpoints,
rejected framing, client auth, SNI and unknown host, and no refresh for
denials. GitHub data operations still deny pending route implementation.
Next run make test-github with git http-backend.

## GitHub E — smart HTTPS

Clone initially failed with exit 128. make test-github passed with a temporary
bare repo, git http-backend and isolated Git 2.43.0. Verified clone, ls-remote,
fetch, fast-forward pull, local status/diff/commit, a 2 MiB random push and
second push after renewal against both remote SHAs. go test -race
./internal/githubapp, make check and git diff --check passed including
Continue, cancellation, read-only policy, path denial and 401 without replay.
CGI buffers chunked input only on the fixture side. Next add the gh matrix
to make test-github. No public upstream contacted.

## GitHub F — repository API and gh

API route tests first failed without apiRoute. make test-github passed with
gh 2.45.0 for REST metadata, two pages of issues, a denied issue, issue and
PR list/view and explicit PR creation. Verified head, base, node, title and
body. Denied unlisted repositories and user API before forwarding. The
gateway removes parent selection from the reviewed RepositoryInfo lookup.
go test -race ./internal/githubapp, make check and git diff --check passed,
including changed documents, duplicate fields, foreign nodes, pagination,
redirects, 304 and throttling. No live App or GitHub validation. Next run
go test -race ./internal/secrets for platform and cloud providers.

## GitHub B follow-up — Secret Service

Missing provider test failed before implementation. go test -race
./internal/secrets, make check and git diff --check passed with a disposable
secret-tool executable, generated RSA PEM, missing executable, oversized
output, diagnostic redaction and non-RSA denial. Linux Secret Service only.
No real keyring accessed. Next test fake AWS and GCP secret CLIs.

## GitHub B follow-up — managed secrets

Fake AWS lookup failed as unavailable before adding the CLI adapters.
go test -race ./internal/secrets, make check and git diff --check passed
with generated PEM from fake aws and gcloud executables. Host identities,
actual providers and cloud permissions remain unverified. Next review the
trust boundaries, then go test -race -count=1 ./... and make test-github.

## GitHub review — credential exposure and failure paths

A new git config --list check exposed the proxy password in process-scoped
http.proxy. Removed that entry and verified HTTPS_PROXY alone works for the
full isolated matrix. A synthetic API diagnostic also reached the client
before response checks. Bound successful API responses to 16 MiB, reject
token echoes and GraphQL errors, and keep Git streaming. make test-github,
go test -race ./internal/githubapp, make check and git diff --check passed.
Tests cover 101 repositories, malicious pagination links, all-repository
grant denial, startup refusal, TLS trust and hostname failures, timeout,
authority and audit sanitization. Next document deployment and run final
uncached checks. No real credentials used for these tests.

## GitHub review — certificate provisioning

The fixture now signs a separate leaf with a disposable CA and delivers only
the public CA to clients. Reject CA leaves and incompatible server usage.
Moved shared password parsing into intercept. go test -race ./internal/githubapp
./internal/cloud ./cmd/ap, make test-github, make check and git diff --check
passed. Next repeat the opt-in suites and document the isolated relay.

## GitHub final verification

Branch codex/github-app-gateway starts at 2883b45. Go 1.27.5, Git 2.43.0,
gh 2.45.0 and Docker 29.10.2 on Linux. Passed the following in order.

```sh
make check
go test -race -count=1 ./...
make test-github
make test-cloud
make test-kube
(umask 022; make test-postgres)
make test-mcp
git diff --check origin/main
```

The first PostgreSQL container exited under the worker's umask 077. The
retry and full sequence passed with 022 scoped to the existing disposable
fixture. Docker, kind and process checks found no remaining containers,
clusters or gateway processes. Local image and build caches remain.
The full branch whitespace check caught a trailing space in clients.sh.
After its removal make check, make test-github and the branch diff check
passed again. The documented CSR and signing commands generated a disposable
leaf that openssl verify accepted for both DNS names.

The [operator guide](github.md) covers the tested network-disabled container
relay, permissions, secret ownership and unsupported operations. The worker
login is reserved for authorized branch and PR publication. No public smoke,
live installation, real keyring, cloud secret, paid call or remote VM forward
tested. Next repeat make test-github when changing Git or gh. Before any
live trial obtain separate authorization for a disposable repository and
least-privilege App. Do not merge the feature PR.

## PR 2 review — bounded secret helpers

The new stdout test retained 70,000 bytes before the fix. A named buffer
prevents io.Copy from bypassing Write. The real subprocess test now accepts
64 KiB and rejects overflow without retaining excess bytes. go test -race
./internal/secrets, make check and git diff --check passed. No live providers.
Next run make test-github with multiple distinct branch tips.

## PR 2 review — Git compression

The expanded 60-tip fixture failed clone with exit 128 and the gzip unit
test received 403. Allow one gzip encoding on authorized upload-pack POSTs
only, with no decompression in the gateway. The CGI backend observed gzip.
go test -race ./internal/githubapp -run RequestEncoding, make test-github,
make check and git diff --check passed. Next exercise numeric REST links.

## PR 2 review — numeric REST pagination

Both issue and pull numeric links failed the new test. Resolve them against
the pinned ID and exact collection, then return only validated name-based
links. Wrong repositories, collections, origins and invalid queries are
discarded. go test -race ./internal/githubapp -run CanonicalPagination,
make test-github with a numeric next link, make check and git diff --check
passed. Next verify the gh detail queries against stricter fake responses.

## PR 2 review — current GraphQL fields and fixture fidelity

Both detail documents failed the new selection test and stock gh issue view
failed against a fixture rejecting projectCards. After exact authorization,
omit the retired selections from the reviewed outbound queries. The fixture
checks separate expected documents for all rewritten queries and returns
operation-specific results. go test -race ./internal/githubapp -run
'DetailDocuments|TestAPI', make test-github, make check and git diff --check
passed. Live schema and permissions remain unverified. Next exercise the
production TLS transport and canceled refresh callers.

## PR 2 review — refresh lifetime

Canceling the first caller originally returned a transport error and
blocked the next client. The gateway now owns one bounded refresh while
each client can cancel its own wait. Failure backoff still applies to real
grant failures. Five race runs of RefreshSurvives, TestTokens and
GrantPagination, make check and git diff --check passed. Next exercise
the production transport with local TLS fixtures.

## PR 2 review — TLS coverage

The previous negative test built its own transport. The local grant and
data fixtures now use the production factory, replacing only socket dialing
and trusted roots. Both upstream hostnames produce the intended certificate
errors for a trusted wrong name and an unknown issuer with a correct name.
go test -race ./internal/githubapp -run 'UpstreamTLS|Boundary', make check
and git diff --check passed. Next rerun the baseline and opt-in suites.

## PR 2 review — final verification

All seven review findings have regression coverage on codex/github-app-gateway.
make check and go test -race -count=1 ./... passed. The following opt-in
checks passed sequentially with disposable fixtures.

```sh
make test-github
make test-cloud
make test-kube
(umask 022; make test-postgres)
make test-mcp
git diff --check origin/main
```

Git 2.43.0 and gh 2.45.0 passed the expanded matrix. PostgreSQL used the
same process-local fixture mask as before. No live App, provider identities,
public smoke or real repository writes were used for testing. Next repeat
make test-github before changing the reviewed client documents or Git
transport. A live App trial still requires separate authorization.

## Next worker — one daemon and shared secrets

PR #2 merged at `4e3c362`. Earlier next actions describe historical runs.
The [implementation plan](superpowers/plans/2026-12-15-unified-daemon.md)
and `.microvm.d/task.md` replace the original five-mode assignment.
Start with `make check`, then task 1. The current runtime still accepts
one mode per process. This handoff changes documentation only. Combined
startup, the v2 example and shared provider behavior await implementation.

Planning baseline passed `make check` including race tests, vet and all six
v1 examples. The plan's YAML snippets parsed and the handoff links resolved.
No guest, Docker integration or live provider checks ran for this docs change.

## Unified daemon 1 — shared resolver

On codex/ap-unified at 6c8c8ac, baseline make check and the pinned Go
guidance CLI passed. TestResolve first failed to build without SecretSource
and Resolve. Added bounded byte resolution, structured AWS SecretString
decoding and separate RSA parsing. Race tests for config, secrets and githubapp,
make check and git diff --check passed. Helpers were disposable fakes.
Installed missing guest gh 2.45.0 via apt. No live providers tested.
Next run TestSecretRotation and migrate the v1 consumers.

## Unified daemon 2 — credential consumers

TestSecretRotation initially failed to compile against string-only kube
tokens. All daemon credentials now use SecretSource. V1 scalar fields
normalize before strict validation, including trimmed PostgreSQL password
files and untrimmed environment passwords. V2 database secrets will preserve
exact bytes. Tested token rotation, recovery, denied requests, bounded cloud
refresh, invalid TLS keys and password preservation. Fixed a stale client
fixture reference. go test -race ./internal/..., make check and git diff
--check passed. No live providers or opt-in fixtures run yet.
Next run TestStartupRollback and TestShutdown for the supervisor.

## Unified daemon 3 — supervisor

TestStartupRollback and TestShutdown first failed without gateway.Run.
Preparation now precedes reservation of every primary and always-on socket.
The supervisor tracks hijacks, cancels refreshes and waits for handlers,
database sessions and servers. Five race runs of gateway and database,
make check and git diff --check passed. A disposable v1 HTTP subprocess
exited cleanly on SIGTERM, restarted on the same port and exited on SIGINT.
Hijack tests use local HTTP handlers. Real kube upgrade and combined process
coverage follow in task 5. Next run TestReadDaemon and TestCombinedConflicts.

## Unified daemon 4 — combined configuration

TestReadDaemon and TestCombinedConflicts first failed without ReadDaemon.
Implemented strict v2 sections in stable order, shared validation, endpoint
and normalized source conflict checks, the combined example and migration.
All CLI commands now use the daemon reader. Race tests for config and
cmd/agent-proxy, make check, the rebuilt bin/agent-proxy check -config
examples/combined.yaml and git diff --check passed. Offline tests use
missing files, an empty PATH and an occupied port. Reference checks cannot
detect equal values stored under different names. Next run TestCombinedProcess
and all six handlers with a synthetic installation grant, then local fixtures.

## Unified daemon 5 — local acceptance on codex/ap-unified

This supersedes the pre-implementation handoff. The branch starts at
6c8c8ac after merged PR #2. The shared resolver (6c5f90a), v1 credential
consumers (e15039c), supervisor (4f2a67e) and combined reader (a365807)
are exercised together in this milestone.

TestCombinedProcess built both CLIs and passed on the first run. One v2
process denied HTTP, listed only the assigned MCP tool, denied the MCP token
on PostgreSQL control, ran all three ap operations, stopped on SIGTERM with
a TCP connection to the data port and released every address. TestAllListeners
used temporary certificates, an in-memory GitHub grant transport and a
local TLS cluster backend. It exercised six simultaneous handlers, crossed
CONNECT passwords, client certificate enforcement and cancellation with
pending CONNECT handshakes and a WebSocket upgrade. Five race runs of gateway and
database passed. Added a direct regression for daemon-owned refresh shutdown.

Two review tests exposed gaps. Encoded gcloud output needed decoding to
preserve secret bytes through CLI formatting. Checked the installed SDK
formatter offline with synthetic data and tested exact size limits with a
fake executable. Public TLS and pinned client certificate paths could
alias secrets across modes. The checker now rejects those references.
It cannot detect symlinks or equal values at different sources. V2 PostgreSQL
file passwords preserve spaces and newlines. V1 password files retain trimming.

Guest versions were Ubuntu 24.04.5 amd64, Go 1.27.5 (module 1.27.1),
Make 4.3, GCC 13.3.0, Docker client/server 29.10.2, Git 2.43.0, gh 2.45.0,
socat 1.8.0.0, OpenSSL 3.0.13, curl 8.5.0, Google Cloud SDK 595.0.0,
kind 0.33.0, kindest/node v1.37.0, kubectl v1.37.4, psql and PostgreSQL
16.16, Python 3.12.16 and MCP SDK 1.26.0. The guest initially lacked gh,
installed from the Ubuntu archive. No worker login was used.

The first sequential release run passed with disposable client state.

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

Repeated the entire sequence after tightening certificate conflict checks.
Both runs passed without fixture failures or retries. The two PostgreSQL
403 responses were expected denials. All seven examples passed. Local
Markdown links and anchors checked out. The fixture scripts removed both
kind clusters, database storage, scratch clients and temporary credentials.
Removed the guest fixture images and newly created empty kind network.
Verified no containers, volumes, images or running agent-proxy remained.
Only Docker's default networks remained. Guest package and build caches
may persist until teardown.

No public smoke, live GitHub App, cloud identity, keyring or managed secret
store was exercised. Synthetic grants and executables cannot establish
live compatibility. These results describe the original implementation run.
Next run `make check` after integration, then the sequence above before
release. Live provider trials need separate authorization.

## PR 3 self-review — resolver and file lifetime

Rechecked 4e3c362..865103a on codex/ap-unified. Baseline make check passed.
GOPROXY=off could not load deprecation metadata, so the pinned guidelines
CLI ran from the local module download cache via a file proxy.

A piped secret-tool fake originally added a newline. With the host-supplied
pipe semantics, the resolver dropped a real LF and accepted 65,537 bytes
ending in LF. The fake and resolver now preserve every byte. A FIFO
outlived a canceled lookup. Secrets and PEM inputs now open nonblocking
and require regular descriptors. A fake keyring helper also received
unrelated daemon secrets. Helpers now inherit selected identity settings.
Review the documented environment list when migrating provider setups.
Regular files on a stalled filesystem still depend on OS I/O completion.

The failing pipe, size, FIFO and environment tests now pass. V1 trimmed
and v2 exact PostgreSQL file passwords have separate coverage. Uncached
race tests for secrets, kube, database, githubapp and cloud, make check
and git diff --check passed. No real keyring or provider was used.
Next run strict schema and v1 compatibility regressions.

## PR 3 self-review — schema boundaries

Reproduced silent fractional version, port and App ID truncation, a binary
YAML field name bypassing the v1 scalar conversion, an empty extra HTTP
mode, a boolean environment name, an empty v2 refresh alongside a token,
and a normalized kube certificate collision. Legacy empty unused alternatives
and aliases failed to load. The strict decoders now read the original bytes
with separate v1 field types before common validation. These regressions,
uncached race tests for config and cmd/agent-proxy, make check and
git diff --check passed. Null and merge keys remain intentionally unsupported.
Next exercise client disconnects, data-port peers and six-mode operation.

## PR 3 self-review — isolation, lifecycle and final verification

Reviewed the entire change from 4e3c362 through the five implementation
commits and rechecked the review fixes. The first two fixes are 4c13fdb
and 47af253. Restored the base worker prompt to keep VM task assignments
out of the daemon change. Treat that old prompt as historical.

New failing tests reproduced acceptance of unassigned PostgreSQL data peers,
duplicate bearer headers and ambiguous Origin headers. Go handled OPTIONS *
ahead of listener checks and inside the GitHub tunnel. Those requests now
reach policy checks. These 200 responses did not demonstrate upstream access.
A disconnected cloud client left its request running. A stalled TLS peer
blocked cleanup of hijacked sockets. A failed GitHub grant left idle transport
cleanup undone, and separate MCP gateways reused the same connection pool.
The focused regressions now pass. The race detector also caught unsynchronized
log inspection in the cloud test, which now reads a disposable log file.

The original six-handler test assembled incomplete configurations directly.
It now parses one valid v2 document and checks HTTP policy, authenticated
CONNECT and TLS, a failed cloud lookup, GitHub denials and synthetic grants,
Kubernetes mTLS and WebSocket teardown, PostgreSQL control and MCP initialize.
The three-mode subprocess test now waits for a PostgreSQL password challenge
before SIGTERM. This proves admission into authentication, not a SQL session.
The subprocess binaries use ordinary builds. Repeated in-process race tests
cover cancellation during bind, separate rollback failures, sibling shutdown,
stalled TLS and immediate address reuse.

Passed sequentially in the guest with isolated homes and offline Go modules

- `go test -race -count=5 ./internal/gateway ./internal/database`
- `make check` including vet and all seven examples
- `go test -race -count=1 -timeout 45s ./...`
- `make test-github` with Git 2.43.0 and gh 2.45.0 in offline Docker
- `make test-cloud` with Google Cloud SDK 595.0.0 against local fakes
- `make test-mcp` with the build command replaced by a verified local
  image check. Recovered the previous fixture from guest BuildKit history
  47cn43zh3xuvvxro2l1lad9df, checked SHA-256 for the manifest, config and
  every layer, compared fixture.py with the checkout and used --pull=never.
  SDK listing, calls and denials passed. No fresh pip build was attempted.
- `git diff --check` and `git diff 4e3c362 --check`

Between cloud and MCP, `docker image inspect kindest/node:v1.37.0` and
`docker image inspect postgres:16` both returned No such image. Running
the targets would pull from external registries. The original release runs
predate these fixes. When those images are available locally, next run
`make test-kube` and then `(umask 022 && make test-postgres)`. Local TLS,
protocol and lifecycle tests do not establish stock client compatibility.

Go 1.27.5, Docker 29.10.2, kind 0.33.0, kubectl 1.37.4 and psql 16.16.
Removed the restored image. No containers, images, volumes or agent-proxy
processes remained. Guest build caches may persist. No public smoke, live
providers, real keyring, worker login or GitHub publication used in review.

## PR 3 final guest verification

With public fixture downloads authorized, reran the previously blocked
checks against 7515f7d in order with disposable client state and synthetic
credentials. All three standard targets passed on the first attempt.

- `make test-kube` pulled kindest/node:v1.37.0 and verified client
  certificate enforcement, discovery, pod listing, RBAC denial despite
  caller impersonation, watch, logs and WebSocket exec (etcd 3.7.0).
- `(umask 022 && make test-postgres)` pulled postgres:16. Stock psql
  returned `reader|t` and `LATIN1|integration`. Both control 403s were
  expected. Secret recovery, wrong CA and role denials, active disconnect,
  port reuse, shutdown and log checks passed.
- `make test-mcp` ran the unmodified Docker build and SDK fixture.
  Listing, calls and denials passed across two backends. Pydantic warned
  about an unresolved lifespan annotation during startup. Both servers
  started and shut down successfully.

No code regression was confirmed. These runs supersede the missing-image
blockers and the earlier MCP build substitution. Removed the three fixture
images and empty kind network. No containers, volumes, images or running
agent-proxy remained. Only default Docker networks remained. Build caches
may persist. Live provider and real keyring compatibility remain unverified.

Final `make check` (including all seven examples and vet),
`go test -race -count=1 -timeout 45s ./...`, `git diff --check` and
`git diff 4e3c362 --check` passed. Next step is operator publication of
codex/ap-unified to update PR 3. No push was performed by the reviewer.

## Next worker — configuration and keyring

PR #3 merged at `91b8a89`. The baseline passed `make check` with all seven
examples. Start with the [new assignment](../.microvm.d/task.md) and test
the existing keyring integration against a disposable Secret Service.
The new CLI and defaults remain planned. The profile enables Tern and
login transfer, so keep tests isolated from worker credentials.

## Linux keyring on codex/ap-ux

Baseline fc75e5d follows merge 91b8a89. Baseline and updated make check,
git diff --check and make test-keyring passed. Ran the pinned Go guidelines
CLI. Installed guest libsecret-tools, GNOME Keyring, dbus and GLib tools,
retaining the guest procps configuration. Existing consumers share Resolve.
The opt-in six-handler test substitutes keyring mappings throughout,
uses real TLS and App PEM, rotates the kube token and startup MCP secret,
and tests missing, locked, disconnected and stalled lookups. PostgreSQL
password bytes were checked at the resolver, not against a live database.
secret-tool 0.21.4 truncated a 65536-byte store to 8192 with exit zero.
8000 bytes and trailing whitespace round-tripped. Next run make check
with minimal configuration examples. No live providers tested.

## Minimal v3 policies

make check passed with eight examples. git diff --check and
bin/ap config show --effective -config examples/minimal.yaml passed.
V3 keeps stricter legacy schemas unchanged. Tests exercise six defaults,
redaction, invalid overrides and mixed PostgreSQL DNS answers. No live
DNS or provider call. Next implement managed provisioning and test
repeat init and failed startup in a temporary working directory.

## Managed daemon

make check, make test-keyring and git diff --check passed. Real ap
subprocess checks cover repeat setup, failed binds, duplicate start,
refusing a non-socket, stale socket recovery, status, stop and port reuse.
The isolated keyring now also runs init twice and starts and stops with
generated cloud and MCP credentials. State moved to the user config
directory to avoid trusting the current checkout for client settings.
Policy edits require fresh setup. No real provider or system trust changes.
Next exercise concurrent psql ownership and provisioned kubectl.

## Provisioned clients and PostgreSQL ownership

make check and git diff --check passed. After tightening child environment
and psql options, go test -race -count=1 ./cmd/ap passed. Subprocess tests
with synthetic client executables verify streams, exit 37, concurrent
invocations and preservation of a manually opened listener. Adapted stock
client fixtures for provisioned settings. Compatibility still needs the
sequential integration run. Next run make check and the release sequence
in docs/development.md.

## Final managed setup verification on codex/ap-ux

Local milestones 0709f35 (isolated Secret Service), dcfc35f (v3 and
effective settings), 27f3bb4 (managed lifecycle) and 901e61c (clients)
follow the worker baseline fc75e5d. Final review tightened state ownership,
credential checks, CLI help and fixture coverage. Updated the workflow,
operator guide, agent skill and roadmap.

Passed in order with synthetic identities in the Linux guest:

- `make check` with Go 1.27.5, downloads disabled, race tests, vet,
  formatting and eight valid examples.
- `go test -race -count=1 -timeout 45s ./...`. Coverage includes
  initialization rollback, stale socket and permission checks, signal
  forwarding, concurrent PostgreSQL clients and a deterministic DNS dial
  check with one lookup, a pinned IP and the configured TLS hostname.
- `make test-keyring` with generated secrets, private bus and four tagged
  test binaries. Confirmed PostgreSQL password and cloud token rotation
  at their consumer functions, App JWT verification after RSA rotation,
  real TLS PEM, per-request kube token replacement and startup MCP token
  retention. A separate `DBUS_SESSION_BUS_ADDRESS=synthetic bash
  integration/keyring.sh` exited nonzero as intended.
- `make test-github` with Git 2.43.0 and gh 2.45.0, generated local leaf
  and client password, network-disabled container and synthetic grants.
- `make test-cloud` with stock gcloud and local fake APIs.
- `make test-kube` with kind, stock kubectl, discovery, watch, logs,
  exec, RBAC denial and pod listing, including fresh v3 managed mTLS.
- `(umask 022 && make test-postgres)` with postgres:16 and stock psql.
  Both legacy and fresh managed v3 returned reader|t. Verified temporary
  listener cleanup and preservation of an existing manual listener.
- `make test-mcp` with both SDK backends, listing, calls and denials.
  Pydantic warned about the unresolved lifespan annotation. Both servers
  started and stopped successfully.
- `bin/ap --help`, offline effective display with a nonexistent bus,
  `git diff --check` and `git diff --cached fc75e5d --check`.

Removed guest fixture images and the empty kind network. No containers,
volumes, images, managed processes or test keyrings remained. Installed
guest packages and build caches may persist. No live provider, personal
keyring, worker login, public smoke, host changes or publication.
No remaining local test blockers. External DNS and system-root database
compatibility, other Secret Service implementations and real provider
grants remain unverified. Policy changes and certificate renewal require
fresh setup. Next offline review command is
`bin/ap config show --effective -config examples/minimal.yaml`.

## PR #4 defensive review

Reviewed the full 91b8a89..32e9103 diff against the worker task, contributor
instructions, PR description, operator and development docs, examples,
CLI and agent skill. Baseline `make check` passed. Ran the pinned Go
guidelines CLI before edits. Kept the approved worker profile byte-for-byte
at 32e9103, including Tern and GitHub auth, and retained the warning that
future workers receive the full GitHub CLI token when available.

Reproduced and corrected the following issues with disposable fixtures.

- V3 accepted coerced strings, octal numbers and noncanonical booleans.
  It also failed on automatic data ports overlapping reserved endpoints
  and required HOME for a fully supplied HTTP policy. Strict scalar checks
  apply only to v3. The v1/v2 example checks still pass.
- Provisioning could copy a host credential through symlinks, hard links or
  an explicit kube client key reused as an App key. Init now checks existing
  file identities separately from offline validation. Managed state rejects
  writable config parents and linked audit logs. Repeat init checks generated
  daemon credentials, including when Secret Service is unavailable.
- Startup could unlink a live socket. Interruption during a stalled lookup
  left a helper and a control socket behind. Regressions cover both cases,
  including EOF from the helper and exactly one success in five simultaneous
  starts. A separate guest check exposed a disposable socket alias to UID
  65530 using setpriv. It connected but received no stop acknowledgement.
  The owner then ran status and stop successfully.
- Stock kubectl accepted normalized underscore flags and a bundled server
  shorthand in a loopback probe. The wrapper checks the assigned template,
  client file ownership and permissions and rejects conflicting arguments.
  Tests retain attached namespace/output values and exercise psql streams,
  signal forwarding, exit status and overlapping users.
- Disconnect and an extra byte on the control stream could leave leases
  open. Each lease now tracks its socket until EOF, unexpected input,
  disconnect or shutdown. Tests cover replacement and manual listeners.
  An in-memory pgx SSL handshake checked one pinned dial, DNS SNI and
  rejection of a wrong hostname with a private test CA.

Focused verification passed with
`go test -race -timeout 45s -count=3 -run 'TestManaged$|TestDisconnectEndsLease|TestAbandonedLease|TestPinnedTLS' ./cmd/ap ./internal/database`.
`bin/ap --help` and `bin/ap config show --effective -config examples/minimal.yaml`
worked with the latter using an empty environment except for nonexistent
HOME and bus paths. The display redacted credentials. The fixture refused
`DBUS_SESSION_BUS_ADDRESS=synthetic bash integration/keyring.sh` as expected.

Final sequential verification on the reviewed code, with umask 022 and
synthetic identities, returned exit zero for each command in order.

1. `make check` built both binaries, ran offline race tests, formatting,
   vet and validated all eight examples.
2. `go test -race -count=1 -timeout 45s ./...` passed uncached.
3. `make test-keyring` passed with private D-Bus and GNOME Keyring.
   Checked embedded NUL, CRLF, 8000 bytes, PEM, rotation at the tested
   consumer boundaries, locked/missing/unavailable service and cancellation.
4. `make test-github` passed with isolated Git 2.43.0 and gh 2.45.0.
5. `make test-cloud` passed against local fake APIs with stock gcloud.
6. `make test-kube` passed against kind, including managed pod listing.
7. `make test-postgres` returned reader|t in legacy and managed sessions.
8. `make test-mcp` passed SDK listing, calls and denials. Pydantic warned
   about an unresolved lifespan annotation. Both servers shut down.

`git diff --check`, `git diff --cached 91b8a89 --check` and
`git diff --exit-code 32e9103 -- .microvm.d/config.toml` passed.
Removed the three guest fixture images and empty kind network. No containers,
volumes, images, managed processes, helpers or fixture keyring directories
remained. Build caches may persist. No personal keyring or provider login
was used for testing. Publication is limited to the existing PR branch.

Keyring operations now require an explicit DBUS_SESSION_BUS_ADDRESS even
for legacy policies. Supply a dedicated unlocked session. The installed
secret-tool store size limit still applies. File identity checks assume
stable, trusted paths during init and cannot detect equal copies in
independent sources. Same-UID processes remain trusted. Stock tools can
run plugins and subprocesses, so enforce account and egress isolation
separately. No live grants, external DNS, public database trust chain or
other Secret Service implementations were tested. Next offline check is
`make check`.

## GitHub personal authentication on codex/ap-gh-auth

Started clean at merged main 90b815e. Used umask 022 throughout because
the reported baseline 0002 managed init failure concerns writable parents.
Kept those checks unchanged. Baseline make check and the pinned Go
guidelines CLI passed. Added v3 personal auth, optional expected_account,
read defaults, offline redaction and shared refresh with stable identity
checks. Installed guest Secret Service dependencies. Focused config,
githubapp and secrets race tests, make check (ten examples), git diff
--check, effective token example display and make test-keyring passed.
The isolated bus exercised personal token rotation and App key rotation.
No live providers or worker credentials used. Next extend make test-github
to run all three methods and review partial permission policies.

## GitHub personal policy review and stock clients

Reviewed the branch against 90b815e. Personal REST issue endpoints require
both read permissions because they can include PRs. The reviewed issue
detail query uses issue alone when pull_requests is absent. Personal PR
details omit check rollups and the head repository object. Added denial
counts for discovery, receive-pack POST, REST and all reviewed documents,
including invalid head, base and repository IDs. A late 401 during candidate
verification now prevents publication of the rejected value. Added split
Git credential echo and managed token hard-link regressions.

Passed sequentially with umask 022 and synthetic identities.

- `make check` including ten examples, formatting, vet and race tests
- `go test -race -count=1 -timeout 45s ./...`
- `make test-keyring` with a private bus and disposable GNOME Keyring
- `make test-github` with Git 2.43.0 and gh 2.45.0 in network-disabled
  Docker. App, isolated stored gh login and file token runs cloned,
  fetched, pushed across refresh, paginated and created a synthetic PR.
  Separate gh and token runs denied writes with omitted permissions.
- `git diff --check` and the branch whitespace check against 90b815e.
  No VM files changed. No fixture containers remained.

Also ran repeat ap init, failed ap start, ap status and failed foreground
serve in temporary homes with a missing login and an invalid token.
Neither left a control socket. Positive GitHub traffic used the real managed
leaf and password with an injected local upstream in process. No successful
live daemon login, external provider, personal keyring or public smoke test.
The worker login is reserved for authorized publication. The baseline
umask 0002 issue remains separate. No local blockers. Next run
`make test-github` when changing gh or its reviewed operations.

## PR 5 independent self-review from 90b815e

Reviewed 13b8a23 and 6086b55, including v1/v2 App compatibility, strict
v3 selection, credential resolution, identity pinning, refresh lifetime,
managed provisioning and all Git, REST and reviewed GraphQL routes.
Baseline make check passed with cached tests. Ran the pinned Go guidelines
CLI before edits. Reproduced these failures with synthetic data.

- Reassigning a cached repository name exposed replacement metadata and
  forwarded six operations. Personal metadata responses now have to match
  the pins. Other authorized personal requests check the selected repository
  immediately before dispatch. A canceled lookup, redirect, 404 or 401
  prevents a write. A 401 also invalidates that credential. Tested cooldown
  and recovery without replay.
- An escaped JSON echo reached the client and a PR diff Accept header
  reached the API. Check decoded strings and fix the API representation
  to JSON. Stock Git rejected HEAD as a branch, while both PR mutations
  accepted it as either ref. They now reject it before forwarding.
- A single-line synthetic hosts.yml recognized by the real gh CLI was
  copied through a hard link as an MCP client token. Protect the selected
  login path like an explicit token at validation and provisioning.
  Regression tests cover HOME, XDG_CONFIG_HOME and GH_CONFIG_DIR.
- Personal verification accepted whitespace identifiers, Unicode case
  lookalikes and a 1 MiB opaque node ID. Require printable non-space ASCII
  and bound retained personal node IDs to 1,024 bytes.

Under umask 022 the focused GitHub regression selection passed three race
runs. The following final sequence passed with exit zero.

1. `make check` built both commands and passed formatting, race tests, vet
   and all ten example checks.
2. `go test -race -count=1 -timeout 45s ./...` passed uncached.
3. `make test-keyring` passed managed setup and all four tagged packages
   on a disposable bus with GNOME Keyring.
4. `make test-github` passed all five Docker cases with Git 2.43.0 and
   gh 2.45.0. Both personal write cases rejected a different numeric
   account under the same login and recovered after the original account
   returned. App renewal and personal read-only denials passed.
5. `git diff --check`, `git diff 90b815e --check` and
   `git diff --exit-code 90b815e -- .microvm.d` passed. Docker listed no
   remaining containers.

In isolated homes both new examples passed offline check, redacted display
and repeat init. Managed start, status and foreground serve failed as
expected without a stored login or available keyring. No control socket
remained. Successful GitHub requests used the in-process gateway with
managed client material and local fixture transport. No live GitHub,
external provider, worker identity in tests or personal keyring. The
reported baseline umask 0002 issue remains separate.

The extra per-operation lookup costs API quota and has a ten-second bound.
It cannot make name resolution atomic with the following upstream request.
Large allowlists may exceed the shared 30-second refresh deadline.
No local blockers. Next repeat `make test-github` after any gh document
or credential change. Publication is limited to the existing PR 5 branch.

## Worker startup reliability

The agent-proxy profile now runs only the base hook. New workers can
open Codex even if module downloads or tests fail. Run `make check` in
the task. The guest's umask 0002 reproduced a TestManaged failure because
the temporary config parent was group-writable. The fixture now sets 0700.
Production permission checks are unchanged. Uncached race tests for
cmd/ap and internal/managed passed under 0002. The full `make check`,
`git diff --check`, `microvm config` and `microvm base info` passed.
The existing base matches. Next verify a fresh worker skips setup builds.

## PR 5 integration with main

Merged the startup fix from a7911a6 into the PR branch. Both handoff
records are retained. The combined tree passed make check and an uncached
full race run under umask 0002, including the previously failing TestManaged.

## Development worker profile

Fresh Firecracker smoke testing used the merged helper (3be9925) and
agent-proxy (01df1c5). The smoke VM used 2 CPUs and 3 GiB. The committed
profile keeps 4 CPUs and 8 GiB. Both requested forwards reported healthy.
Web requests reached the audit listener, stock Git and gh read the assigned
repository, and an unlisted Git remote returned 403. The guest had no
personal GitHub CLI login. The HTTP proxy is advisory.

An empty module cache blocked the first offline make check. After
go mod download and go mod verify, make check passed. Next verify that
the branch push and PR creation appear in the host GitHub audit log.
