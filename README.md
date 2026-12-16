# agent-proxy

Give AI agents access to your infrastructure without giving them your upstream credentials.

Run a local gateway with a YAML policy. Let an agent use curl, gcloud, kubectl,
psql, Git, gh or an MCP client. Keep the cloud token, Kubernetes service account and
database password on the gateway. The agent still needs a way to authenticate
locally, and it can exercise the permissions you delegate.

**Development preview.** Start with the HTTP proxy. It needs no account or keys.

## Try it in two terminals

On Linux with Git, Go 1.27.1 or newer, Make and curl, run

```sh
git clone https://github.com/dsolsona/agent-proxy.git
cd agent-proxy
make build
bin/agent-proxy check -config examples/local.yaml
bin/agent-proxy serve -config examples/local.yaml
```

In a second terminal, send two requests through the same listener.

```sh
curl -q --noproxy '' -x http://127.0.0.1:3128 -I http://denied.invalid/
curl -q --noproxy '' -x http://127.0.0.1:3128 -I https://example.com/
```

Expect `403 Forbidden` for the first request. The second opens a CONNECT
tunnel and contacts example.com. Watch the JSON decisions in the first
terminal. Press Ctrl-C there to stop the gateway.

## Manage one local daemon

On Linux, stop the foreground process before trying the same policy
with the managed commands.

```sh
bin/ap config show --effective -config examples/local.yaml
bin/ap init -config examples/local.yaml
bin/ap start
bin/ap status
bin/ap stop
```

[Version 3](examples/minimal.yaml) shows all six modes with loopback
defaults. Keep only the modes you need. Read the [migration and setup
guide](docs/README.md#migrate-to-version-3) before enabling credentials.
Init generates missing local authentication and scoped TLS material.
Use `--keyring` for generated daemon secrets on an unlocked Linux
Secret Service. File, environment, keyring, AWS and GCP references remain
available for host secrets. No system trust store changes are needed.

Keep the operator directory and original YAML private. Distribute only
the assigned client files. Provisioned clients can use `ap psql staging`,
`ap kubectl staging get pods`, `ap git`, `ap gh` and `ap gcloud`.
PostgreSQL uses a local password and verified upstream TLS. Kubernetes
uses local mutual TLS and explicit upstream RBAC. GitHub and Google
Cloud use separate authenticated HTTPS interception listeners. MCP uses
a local bearer token. For Git smart HTTPS and reviewed gh commands, the
daemon can use a [stored gh login](examples/github-gh.yaml), a
[personal token](examples/github-token.yaml) or a GitHub App. Give clients
only their local password and public trust material. HTTP tunnels have no injected identity.

## Run several listeners together

One foreground process serves one trust boundary. Enable any combination of
the six modes in a private version 2 file. Each has its own port, peer check
and policy. The [combined example](examples/combined.yaml) includes HTTP,
PostgreSQL and GitHub. Check it offline, then provision only the modes you
need using the [operator guide](docs/README.md).

```sh
bin/agent-proxy check -config examples/combined.yaml
# After preparing a private config.yaml and the required host credentials
bin/agent-proxy serve -config config.yaml
```

Wait for the JSON `ready` event. A failed startup releases every port.
Restart after policy changes. Version 1 remains supported. Review the
[stricter checks and migration notes](docs/README.md#migrate-two-v1-files).
Keep the YAML, private server keys and provider credentials on the trusted
side. Give each client only its endpoints, public trust material and assigned
local authentication. Ordinary HTTP CONNECT tunnels carry no injected identity.

| Task | Guide | Example |
| --- | --- | --- |
| Restrict web destinations and ports | [HTTP and HTTPS](docs/http.md) | [local.yaml](examples/local.yaml) |
| Read Google Cloud resources with gcloud | [Google Cloud](docs/gcloud.md) | [cloud.yaml](examples/cloud.yaml) |
| Give kubectl a dedicated cluster role | [Kubernetes](docs/kubernetes.md) | [kube.yaml](examples/kube.yaml) |
| Open and close named database listeners | [PostgreSQL](docs/postgresql.md) | [postgres.yaml](examples/postgres.yaml) |
| Expose selected tools from local servers | [MCP](docs/mcp.md) | [mcp.yaml](examples/mcp.yaml) |
| Use Git and selected gh commands | [GitHub (experimental)](docs/github.md) | [github.yaml](examples/github.yaml) |

## Using it with agents

- [Install the optional Codex or Claude Code skill](docs/agents.md) to teach an
  agent how to use an existing gateway.
- [Develop in a Firecracker VM with microvm-helper](docs/development.md). See the [microvm-helper repository](https://github.com/dsolsona/microvm-helper) for installation.
  The proxy also runs standalone.

**Isolation matters.** Proxy variables alone cannot prevent direct network
access. An agent that can read the gateway's files can read its credentials.
Keep upstream secrets outside the agent's trust boundary and restrict direct
egress separately.

[Development and tests](docs/development.md) · [Roadmap](docs/roadmap.md) · [Verification notes](docs/progress.md)
