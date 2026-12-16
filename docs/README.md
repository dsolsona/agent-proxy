# Operator guide

[Quickstart](../README.md) · [Agent setup](agents.md) · [Development](development.md)

## Run a gateway

Run commands from the repository root. `make build` produces two programs.
The operator can [manage one daemon](#manage-a-local-daemon-on-linux)
with `bin/ap` or run `bin/agent-proxy` in the foreground. Clients can use
[provisioned settings](#use-provisioned-clients) with `bin/ap`.

Start by copying the closest [example](../examples/) into a private directory.
For the HTTP example the complete sequence is

```sh
umask 077
mkdir -p .local
cp -n examples/local.yaml .local/web.yaml
# Edit .local/web.yaml before starting the process.
bin/agent-proxy check -config .local/web.yaml
bin/agent-proxy serve -config .local/web.yaml
```

`check` validates one YAML document offline. Unknown fields fail. It does
not open secret files, bind sockets or verify upstream access. `serve`
runs in the foreground. Stop with Ctrl-C and restart after policy edits.
Both commands default to `config.yaml`. Relative paths resolve from the
process working directory, even if the YAML lives elsewhere.

## Configure the listener

| Field | Meaning |
| --- | --- |
| `version` | Use `3` for defaults, `2` for explicit settings or `1` for a single legacy section. |
| `worker` | Audit label, required before v3. It provides no authentication. |
| `listen` | Local IPv4 address and nonzero port. Choose a distinct endpoint for each section. |
| `peer` | Exact source IPv4 address the listener accepts. Processes can share this address. |

Add each enabled mode once at the top level. The examples use these ports.

| Section | Port | Client needs | Gateway keeps |
| --- | --- | --- | --- |
| [http](http.md) | 3128 | Proxy URL | Destination policy |
| [cloud](gcloud.md) | 3130 | Public CA, local password and ap | TLS key and cloud identity |
| [kube](kubernetes.md) | 3131 | Generated kubeconfig, client key pair and gateway certificate | Service account, cluster CA and gateway key |
| [postgres](postgresql.md) | 3132 | ap, control token and local database password | Upstream password and database CA |
| [mcp](mcp.md) | 3133 | Endpoint and local bearer token | Tool assignments and backend access |
| [github](github.md) | 3134 | ap, public CA and local CONNECT password | TLS key and host gh login, personal token or App credentials |

## Migrate two v1 files

Keep the v1 files for rollback. To combine [HTTP](../examples/local.yaml)
and [PostgreSQL](../examples/postgres.yaml), copy
[combined.yaml](../examples/combined.yaml) to `.local/config.yaml` and
remove the entire `github` section. Keep one `version: 2` and one `worker`
label. Copy each old `listen` and `peer` under its mode, then transfer the
policy, including your HTTP ports and allowlist. Use the same working directory.

Convert secret paths to mappings such as `control: {file: .local/control}`.
For a database resource change the old `env: DB_PASSWORD` to
`secret: {env: DB_PASSWORD}`. For a password file use
`secret: {file: .local/upstream}` and remove any formatting newline.
V2 preserves every upstream password byte. V1 still trims password files.
Public certificates, pinned client certificates and CAs stay plain paths.

Check offline, stop the previous processes, then start the combined gateway.

```sh
bin/agent-proxy check -config .local/config.yaml
bin/agent-proxy serve -config .local/config.yaml
```

Keep client endpoints unchanged. Never copy the combined file to a client.
Omit unused sections entirely. Null values, merge keys, mixed schemas,
fractional numbers and duplicate fields fail validation. V2 also rejects
aliases and requires string values for `file` and `env`. V1 still accepts
simple scalar aliases and empty unused token or database password alternatives.
Reserve all assigned PostgreSQL ports, including idle ones. No configured
backend may point to a daemon endpoint.
Client secrets must use distinct sources from each other and from host keys
and credentials. Keep public listener certificates and client pins separate
from all secret files. The checker compares references, including cleaned absolute
file paths. The offline checker cannot detect aliases on disk.
Before copying client credentials, init additionally checks existing file
identities, including the explicit kube client key. Keep the source tree
trusted and stable during setup. Independent copies of the same secret
cannot be detected.

## Resolve host secrets

In v2 and v3 use one source per secret. These are alternatives for a token field.
Use the same mappings for other secret fields in the table below.

```yaml
token: {file: .local/token}
# token: {env: SERVICE_TOKEN}
# token: {keyring: {service: agent-proxy, account: staging}}
# token: {aws_secrets_manager: {secret_id: staging/token, region: eu-west-1}}
# token: {gcp_secret_manager: {project: example-dev, secret: staging-token, version: latest}}
```

| Fields | When the daemon resolves them |
| --- | --- |
| `cloud.key`, `github.key`, `kube.key` | At startup, paired with the public server certificate |
| `cloud.password`, `github.client_token`, `mcp.token`, `postgres.control`, `postgres.password` | At startup. Rotate client copies and restart together. |
| `cloud.token`, `kube.token` | On each authorized request |
| `postgres.resources.*.secret` or v3 `postgres.connections.*.password` | After local authentication on each new session |
| V3 `github.auth.token` or `auth: gh` | At startup and on demand after five minutes or rejection. See [personal authentication](github.md#use-a-personal-identity-on-the-host). |
| `github.private_key` | During startup grant verification and each installation refresh |

Use regular files for secrets, certificates and CA bundles. Pipes and devices
are rejected so an absent writer cannot stall startup or shutdown. Replace
frequently read token files atomically. The daemon reads piped `secret-tool`
output verbatim. A final newline counts toward the 65,536-byte limit and
is part of a v2 upstream PostgreSQL password.
Environment sources hold the value itself. Restart to change the process
environment. The other providers run a new `secret-tool`, AWS CLI v2
(SecretString) or `gcloud` process per lookup, which can add latency and
provider calls. Install the helper in `/usr/local/bin`, `/usr/bin` or `/bin`
and provision only the required noninteractive access. Helpers get a fixed
PATH, home, locale and XDG settings plus selected provider settings such
as the D-Bus session address, AWS profile or Cloud SDK configuration.
Check [the environment list](../internal/secrets/provider.go) when migrating.
Keep daemon secret variables separate from those settings. This filtering
does not sandbox helpers running under the daemon account. Helpers have ten
seconds. Secrets must be nonempty and at most 65,536 bytes. The daemon
retains startup credentials and caches verified GitHub tokens. It reads
other upstream secrets at the times shown above. No inline values, interpolation or
fallback source is supported. Cloud alone can replace `token` with an
absolute `refresh` executable as described in the [gcloud guide](gcloud.md).

## Startup and shutdown

Wait for one JSON `ready` event on stderr. Before binding, the daemon prepares
credentials, TLS listeners and the Kubernetes CA and verifies the GitHub
identity or installation grant. A failure here or while reserving required ports stops startup.
Readiness does not check lazy tokens, PostgreSQL upstream passwords or
database CAs. A later lookup failure rejects the affected request or session.
A listener failure stops the group with a nonzero exit.
SIGINT and SIGTERM stop new work, cancel lookups,
close tunnels, upgrades and database sessions, and allow up to five seconds
for graceful HTTP shutdown before forcing remaining connections closed.
This is a shared HTTP grace period. Total exit time can include cleanup
and outstanding filesystem I/O. Use local regular files and helpers
that exit with their parent process. Restart the foreground process to
apply edits. Use separate daemons for unrelated clients or policies.

## Decide where to run it

For a first test, use a trusted local account and disposable credentials.
All authenticated modes require both `listen` and `peer` on `127.0.0.1`.
HTTP can also use a private IPv4 address. The guest's loopback and the
host's loopback are separate. A VM needs a separately secured connection
to those listeners, including any PostgreSQL data ports. This project does
not create that connection or change firewall rules.

Use one policy per trust boundary. Protect gateway files and processes from
the agent. Share only the client material in the table. Restrict direct
access to backends, use the narrowest upstream role available and rotate
local secrets between clients. Keep private files out of Git. Ignoring
`.local/` prevents accidental commits but does not restrict file access.

## When a request fails

| Symptom | First check |
| --- | --- |
| `dedicated loopback listener required` | Use `127.0.0.1` for both addresses in the affected section. |
| Config passes but startup fails | Check port ownership, working directory, file permissions and certificate names. |
| Connection refused | Check that the gateway is running in the expected network namespace and that its port matches the client. |
| Denied request | Match the audit event to the requested operation and check the local credential and upstream role. |
| Successful connection but access is too broad | Check direct routes, inherited credentials and upstream permissions. Stop the gateway while investigating. |

An allow event records a policy decision. It does not guarantee a successful
upstream response. Protect stderr logs, which may contain requested hostnames.

## Linux Secret Service

Secret mappings accept `keyring` in v2 and later. Personal GitHub
authentication requires v3. The `gh` option uses the CLI’s own storage. Install
libsecret-tools and run the operator and daemon in the same dedicated
D-Bus session with an unlocked Secret Service collection. Export that
session's DBUS_SESSION_BUS_ADDRESS explicitly. Keyring helpers fail closed
without it, including with older policies. A headless
service needs its own session bus and noninteractive unlock arrangement.
Do not borrow another user's session. Lookup failures have no fallback.

Provision from a protected regular file via stdin. Keep values out of
shell history, command arguments and terminal output. Check the result
before use. Some secret-tool versions silently store only the first
8192 bytes even when store exits successfully. Use a file source for
larger values. Choose unique service/account pairs.

```bash
set -o pipefail
secret-tool store --label=staging service agent-proxy account staging < .local/input &&
  secret-tool lookup service agent-proxy account staging | cmp -s .local/input -
```

## Migrate to version 3

Start with [minimal.yaml](../examples/minimal.yaml) and remove unused
sections. Keep v1 or v2 to retain the original required fields. V3 defaults
worker to local and uses the table's loopback ports and peer. Use decimal
ports and IDs without leading zeros, literal true or false for always,
and quoted strings for numeric identifiers such as keyring accounts.
Explicit listen and peer still work. HTTP defaults to ports 80 and 443. Always
specify a mode and review the policy. Keep explicit GitHub repository lists and
a dedicated Kubernetes token, server, cluster CA, context and upstream RBAC.
No personal kubeconfig is imported.

V3 supports the same secret mappings. Omit local passwords, tokens,
server cert/key pairs and the kube client pin to use generated material
under the user config directory in agent-proxy/operator. Supply both cert and key together for an override.
Keep upstream credentials explicit. See the effective policy offline with
`bin/ap config show --effective -config examples/minimal.yaml`. The summary
omits secret references and is not a replacement configuration.

Replace postgres.resources with postgres.connections. Split server into
host and optional upstream port (default 5432), rename role to user and
secret to password. Move any fixed listener port to local_port. Remove
first and last. Unassigned ports use 15432–16431 in name order, skipping
fixed database ports, configured listeners and literal upstream endpoints
on the same address. Review assignments after edits.
A custom ca replaces system roots. TLS always verifies the configured
hostname or IPv4 address. DNS uses absolute IPv4 queries per session,
permits private networks, rejects mixed unsafe answers and loopback, and
pins one validated address. Use an explicit IP for loopback databases.

## Manage a local daemon on Linux

Use a dedicated operator account. Start with a reviewed policy in
config.yaml. For an account-free first run use examples/local.yaml.

```sh
bin/ap init -config examples/local.yaml
bin/ap start
bin/ap status
bin/ap stop
```

State lives under `$XDG_CONFIG_HOME/agent-proxy` (default
`~/.config/agent-proxy`). Keep operator/ and the original policy private.
Use an operator-owned config directory without group or other write access.
Only provision client/ to the intended client. The original working directory
is recorded for relative paths. One daemon holds a lock on operator/.
Control uses a private Unix socket with Linux peer UID checks in both
directions. Any process with the operator UID is trusted. Use a separate
account for untrusted clients. Start waits up to 45 seconds for readiness
and allows up to eight additional seconds for cancellation cleanup. Stop waits for
the daemon to release its lock. No PID file or system trust edit is needed.
See operator/audit.log for decisions. Managed startup errors are generic.

V3 init generates omitted local auth and one-year scoped leaf certificates.
Supply `--client-key FILE` for an explicitly pinned kube client certificate.
Use dedicated self-signed server leaves for managed overrides. Init copies
only public leaves and assigned client credentials. It reads explicit local
secrets but does not fetch upstream tokens or request an App grant.
Starting a GitHub listener does contact GitHub.

Add `--keyring` to init to store generated daemon secrets in Secret Service
under random accounts. The client still needs its local copies. Use
`ap start` for that storage option. Foreground serve uses file defaults
or explicit YAML sources. Repeat the same init command to keep existing
material. Repeats check local state permissions, generated daemon key pairs
and generated password/token copies. They do not refresh explicit overrides.
If rollback loses access to Secret Service, remove orphaned generated
accounts from the dedicated collection manually. Changes to policy bytes,
location or storage mode fail closed.
Stop and move the private state tree to a protected backup before a fresh
init for edits or renewal. Reprovision clients and retire old keyring
items separately. Never place operator state in a client checkout.

## Use provisioned clients

Place the assigned client directory at `~/.config/agent-proxy/client`
(or under XDG_CONFIG_HOME) on the isolated client. Alternatively point
AP_CLIENT_DIR at its absolute path. Preserve directory mode 0700 and file
mode 0600 and set ownership to the client account. Use a private, writable
cache directory. Keep the generated kubeconfig unchanged. The wrapper checks
the complete loopback template and rejects connection overrides, including
conflicting flags after a literal double dash. Separate short options from
their values if kubectl would interpret a bundled option as a server override.
Keep each trust boundary on a separate account or in an isolated guest.
Do not hand out operator/ or the original YAML.

```sh
ap connections
ap psql staging -Atc 'select current_user'
ap kubectl staging get pods
ap gcloud compute instances list --project=assigned-project
ap git status
ap gh issue list -R demo/project
```

Install the corresponding stock executables on PATH. Provisioned commands
filter inherited environment variables. Unset legacy AP_CONTROL/AP_TOKEN
and AP_PROXY/AP_CONFIG/AP_CA/AP_CLOUD_PASSWORD to use automatic discovery.
The original complete environment settings still work. The control commands
manage persistent listeners. See [PostgreSQL](postgresql.md) for temporary
access. Kubernetes requires the exact assigned context. Its kubeconfig
references separate local files. Do not add a personal context.

These wrappers configure stock tools. They cannot confine arbitrary commands,
plugins, repository settings, SQL meta-commands or subprocesses. Restrict
egress and filesystem access separately. Use a dedicated account and keep
the operator environment and credentials out of client sessions.
