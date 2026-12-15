# agent-proxy

A standalone local gateway for AI agents. Each process has one YAML policy
and a primary listener. Choose ordinary HTTP/CONNECT, scoped gcloud, Kubernetes,
PostgreSQL control, MCP or GitHub App. The gateway runs in the foreground with JSON
decision logs on stderr. PostgreSQL control also manages local data ports.

**Status** — Development preview. All six modes have local checks. Cloud
tests use synthetic identities and fake services. Read the
[handoff](docs/progress.md) for evidence and [roadmap](docs/roadmap.md) for scope.

## Try it

Use Go 1.27.1 or newer and OpenSSL on Linux. The race detector requires a supported platform and C
toolchain. From this directory run

```sh
make check
bin/agent-proxy serve -config examples/local.yaml
```

In another terminal run `make smoke`. This expects HTTP 403 for a denied
destination and makes a real HTTPS request to example.com. To try a client
without changing your shell configuration run

```sh
curl --noproxy '' --proxy http://127.0.0.1:3128 https://example.com/
```

To customize the policy, copy examples/local.yaml to config.yaml and run
`bin/agent-proxy check` before restarting with `bin/agent-proxy serve`.
Both commands default to config.yaml. The checker validates syntax and policy
without opening a socket. Stop the foreground process with Ctrl-C.

## Policy

- Use `allowlist` for untrusted workloads. List lowercase ASCII domains or exact
  IPv4 literals in `allow`. A quoted `"*.example.com"` covers subdomains at any
  depth and excludes the apex. Explicit `deny` entries take precedence.
- `denylist` permits other destinations. It requires `deny` or `block` and
  rejects `allow`. A domain deny rule cannot prevent access via other names
  or a literal IP.
- `allow_all` accepts no domain rules. Every mode enforces `ports` and the
  address restrictions. Both HTTP and CONNECT can use every listed port.
- Add `block: ["8.8.8.0/24"]` under `http` to exclude an IPv4 network,
  including through DNS. Exclude any public addresses assigned to the host,
  VPN or internal services. The default checks exclude private, loopback,
  link-local, multicast, shared and selected special-use ranges.
- The gateway asks the host resolver for IPv4 addresses, checks all returned
  addresses, and dials the first by IP. A single prohibited answer denies the
  request. There is no fallback, upstream proxy or IPv6 support.
- HTTP requests require absolute URLs. Upgrades are unsupported. CONNECT
  requires an explicit port and has a one-hour maximum duration. It carries
  arbitrary TCP bytes. The gateway cannot verify the encrypted site's identity,
  path or method. Shared hosting and permitted upload services can expose data.
- Logs contain requested hostnames, ports, worker and decisions. Hostnames can
  themselves contain sensitive data. Protect logs accordingly. An allow entry
  records policy evaluation before the upstream connection succeeds.

## Running standalone

The proxy runs without a VM, a launcher or firewall privileges. To route
standard clients through the example instance, start them in a shell with

```sh
export http_proxy=http://127.0.0.1:3128
export https_proxy="$http_proxy"
export HTTPS_PROXY="$https_proxy"
```

The policy applies only to traffic sent through the proxy. A process with
direct network access can ignore proxy settings. If the agent must have no
other network path, enforce that separately in its runtime.

The `worker` field labels audit events. The `peer` check compares the source
IPv4 address. Other processes on the same host can also use a loopback
listener. Use separate trust boundaries for mutually untrusted clients.
For a private network, restrict access to the listener at the host firewall.

## Development

`make fmt` formats Go files. `make check` builds, runs race tests, checks
formatting, runs vet and validates every example. Tests use in-memory connections,
loopback fixtures and a fake resolver. They require no external services. See [AGENTS.md](AGENTS.md)
for development conventions.

### Optional development VM

The [profile](.microvm.d/config.toml) uses microvm-helper with 4 vCPUs,
8 GiB RAM, a 40 GiB sparse disk and guest Docker. It is only a development
environment. Use the following from the repository root with a prepared base.

```sh
microvm run agent-proxy --prompt - < .microvm.d/task.md
```

The helper copies your Codex file login into the worker and launches Codex
without command approval prompts inside the VM. Treat the worker as having
access to that login. GitHub login transfer is off. The worker gets its own
source snapshot and Git branch. Updates on either side do not sync automatically.

Reconnect with `microvm codex agent-proxy`. After closing the task, run
`microvm collect agent-proxy` and review the resulting Git bundle and changes
before integrating them. Include [the handoff](docs/progress.md) when bringing
work back so the next worker starts with the latest checkpoint.

To prepare a fresh base, run `microvm config` and `microvm base --rebuild`.
Use `microvm base info` to inspect the selected image. The helper shares bases
by environment settings. Changes to base.sh alone do not invalidate the cache.
Worker setup runs on the current checkout and needs network access for Go modules.

### Scoped gcloud preview

Run `make test-cloud` with OpenSSL and gcloud installed for a self-contained
loopback experiment. Tests create temporary trust material. The separate
`examples/cloud.yaml` listener requires a host-only TLS key and certificate
covering compute, storage, cloudresourcemanager and servicenetworking under
googleapis.com. Trust only its public CA in the client. Set a unique local
proxy password per listener and give a copy to the assigned client. Generate
it with `(umask 077; openssl rand -hex 32 >.local/cloud-client)`. Restart on
rotation. The file named by `AP_CLOUD_PASSWORD` is a local credential.
Keep it separate from the upstream identity. Use a private host
token file replaced atomically or replace `token` with `refresh: /absolute/helper`.
This trusted executable must select a dedicated least-privilege identity itself
and emit a current access token on stdout per request. It receives only PATH.
Never share the host filesystem with an untrusted client.

```sh
bin/agent-proxy serve -config examples/cloud.yaml
# In a separate client shell with a fresh SDK directory
AP_CLOUD_PASSWORD=.local/cloud-client AP_CA=/path/to/ca.pem AP_CONFIG="$(mktemp -d)" AP_PROXY=http://127.0.0.1:3130 \
  bin/ap gcloud compute instances list --project=agent-proxy-test --format=json
```

The gateway requires proxy Basic authentication on CONNECT. The SDK receives
the local password in its environment and sends it over cleartext loopback.
Protect the client account and local port, including during restarts. Anyone
holding that password can exercise the identity's GET and HEAD permissions
across these four services. This is HTTP/1.1 with one
request per tunnel. No uploads, redirects, gRPC, gsutil or general SDK support.
The wrapper sets defaults and execs the CLI. Client flags can bypass defaults.

### Kubernetes

Use one process and one dedicated local client certificate per named context.
Set the exact cluster API IPv4 and port, cluster CA file and rotating service
account token in a copy of `examples/kube.yaml`. The cluster certificate must
cover the configured IP. Restrict the account with Kubernetes RBAC.

Local connections require mutual TLS. For the staging example, create the
following disposable pair on the gateway host in a private directory.

```sh
umask 077
mkdir -p .local
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 7 \
  -subj /CN=gateway -addext subjectAltName=IP:127.0.0.1 -addext extendedKeyUsage=serverAuth \
  -keyout .local/gateway.key -out .local/gateway.pem
```

On the client, in the private directory where the generated kubeconfig will
live, create a separate key and certificate.

```sh
umask 077
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 7 \
  -subj /CN=staging -addext basicConstraints=CA:FALSE -addext extendedKeyUsage=clientAuth \
  -keyout staging.key -out staging.pem
```

Exchange only public certificates over a trusted channel. Install the client's
`staging.pem` as `.local/staging.pem` on the host. Install the gateway's
`.local/gateway.pem` as `staging-gateway.pem` beside the client's key.
On the gateway host run

```sh
bin/agent-proxy kubeconfig -config config.yaml > client.yaml
bin/agent-proxy serve -config config.yaml
```

Copy `client.yaml` to that private client directory and run
`kubectl --kubeconfig client.yaml api-resources`. The generated file contains
relative file references only. Replace `staging` in client filenames when
changing context names. Rotate both pairs before expiry and restart to load
new certificates. The gateway checks the exact client certificate, rebuilds
headers, verifies cluster TLS and rejects redirects. Streaming covers watches,
logs and v5 WebSocket exec. Legacy SPDY and port forwarding are unsupported.
`make test-kube` uses curl and a temporary kind cluster with temporary exec
rights, keys, home directory and caches.

### PostgreSQL

Run `make test-postgres` with Docker, openssl and psql for a disposable TLS
database. One process serves one authenticated client policy. Use separate
ports and independent random secrets per client. For a copy of
`examples/postgres.yaml`, provision the host CA and upstream password file,
then create the two local secrets and share only those with the client.

```sh
umask 077
mkdir -p .local
openssl rand -hex 32 >.local/control
openssl rand -hex 32 >.local/client-password
bin/agent-proxy serve -config config.yaml
# Separate client shell
export AP_CONTROL=127.0.0.1:3132 AP_TOKEN=.local/control
port=$(bin/ap connect staging)
bin/ap connections
PGPASSWORD="$(cat .local/client-password)" psql "host=127.0.0.1 port=$port user=reader dbname=app sslmode=disable"
bin/ap disconnect staging
```

The client password travels in cleartext on trusted loopback. Protect local
ports from other users, including during restarts. Use standard protocol 3.0.
No cancel channel. Disconnect closes sockets, which may leave a running query
until PostgreSQL detects the disconnect. Set server-side statement limits.
pgx handles verified TLS and upstream authentication. Set the exact IPv4
certificate SAN. Run the host without PG-prefixed environment variables.
The host reads `secret` on each authenticated session or accepts `env: DB_PASSWORD`
instead. The checker rejects PG-prefixed secret names. The gateway forwards
printable application names up to 63 bytes and accepts UTF8, UTF-8 and LATIN1
client encodings. Other startup options and encodings are rejected.

Set `port` explicitly for stable endpoints across policy edits. Otherwise the
checker assigns one port per resource in sorted name order from `first` through
`last`, skipping configured ports and the control port. These assignments
survive disconnect, expiry and restart with an unchanged policy. A busy port
fails closed. When changing assignments, stop reconnecting clients and rotate
the local password before restarting the gateway.
`always: true` opens on startup and exempts a listener from expiry until
explicit disconnect. Otherwise `idle` defaults to 15m after the last socket
closes. Bare disconnect requires exactly one listener. The database role
enforces SQL permissions. Use a dedicated role without elevated memberships.

### MCP

Run `make test-mcp` with guest Docker to exercise a Python SDK client and two
disposable FastMCP servers on loopback ports 3133, 8101 and 8102. To serve
your own local tools, edit a copy of `examples/mcp.yaml`, create a private
random client token with `openssl rand -hex 32` and point `token` at its file.
Start the gateway with `bin/agent-proxy serve -config config.yaml`. Configure
the assigned client with HTTP endpoint `http://127.0.0.1:3133/mcp` and
`Authorization: Bearer <client-token>`. Keep the backends inaccessible to
untrusted clients. This preview assumes trusted local backend processes.

The gateway supports stateless Streamable HTTP with JSON responses for
[MCP 2025-06-18](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports).
It handles initialization and [tool operations](https://modelcontextprotocol.io/specification/2025-06-18/server/tools).
Other methods, browser origins, SSE and stateful sessions are unsupported.
Each call rechecks the exact assignment and the backend catalog. For example,
`notes__lookup` maps only to `lookup` on `notes`. The gateway walks up to 32
pages per backend and returns 32 names per page. Listings are rebuilt per
request and can change between pages. Treat tool descriptions and results
as untrusted. Argument validation and tool effects belong to the backend.

### GitHub App (experimental)

Run `make test-github` with Linux Docker, Git, gh, socat and OpenSSL for
offline HTTPS clone, fetch, pull, push, issue and PR checks. The gateway
owns the App key and short-lived installation tokens. Clients receive a
dedicated public CA and revocable local CONNECT password. Use
[the setup guide](docs/github.md) and [example policy](examples/github.yaml)
for the supported Git and gh commands, isolated client relay and limitations.
Live GitHub and real secret providers remain unverified.
