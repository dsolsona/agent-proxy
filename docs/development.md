# Developing agent-proxy

[Operator guide](README.md) · [Contributor instructions](../AGENTS.md) · [Handoff](progress.md)

## Verify changes

Use Linux, Go 1.27.1 or newer, Make and a C toolchain for the race detector.
Run `make fmt` after Go edits. Run `make check` to build both binaries, run
race tests, check formatting, run vet and validate every example. Run
`go mod download` separately on a fresh guest. The check target disables
module and toolchain downloads and clears integration switches.

`TestCombinedProcess` builds temporary CLI binaries and runs HTTP, MCP
and PostgreSQL in one subprocess. The child binaries use ordinary Go builds.
The race detector covers the test process, including `TestAllListeners`.
That test loads a six-section v2 document, checks TLS on both CONNECT
listeners, upgrades a local Kubernetes stream and exercises PostgreSQL
control and MCP initialization. A fake transport handles GitHub grants.
The cloud token is intentionally absent to test failure isolation.
Use `go test -race -count=5 ./internal/gateway ./internal/database`
to repeat lifecycle tests. Keep GitHub grant transport injection internal.
The default suite needs OpenSSL and makes no live provider calls.

Run the local release checks sequentially in a disposable guest.

```sh
make check
go test -race -count=1 -timeout 45s ./...
make test-keyring
make test-github
make test-cloud
make test-kube
(umask 022 && make test-postgres)
make test-mcp
git diff --check
git status -sb
```

Public smoke and live provider trials are separate opt-in checks.
Leave fixture ports free. Docker fixtures may pull images and download packages.

| Target | Requires | What it exercises |
| --- | --- | --- |
| `make smoke` | curl and the running HTTP example | Denied HTTP and live HTTPS to example.com |
| `make test-cloud` | OpenSSL and gcloud | Local fake APIs, TLS and the stock CLI |
| `make test-kube` | Docker, kind, kubectl, curl and OpenSSL | Disposable cluster, discovery, RBAC, watch and exec |
| `make test-postgres` | Docker, OpenSSL and psql | TLS database, listener lifecycle and role checks |
| `make test-mcp` | Docker | SDK discovery and calls across two backends |
| `make test-github` | [Linux fixture prerequisites](github.md#try-the-offline-fixture-first) | Git smart HTTPS, issues and pull requests against synthetic services |

## Optional Firecracker worker with microvm-helper

The separate [microvm-helper](https://github.com/dsolsona/microvm-helper) repository provisions disposable Linux
workers. With the two repositories checked out side by side, read
`../microvm-helper/README.md` for host prerequisites and installation.
The gateway itself needs no VM.

The [development profile](../.microvm.d/config.toml) requests 4 vCPUs,
8 GiB RAM, a 40 GiB sparse disk and Docker inside the guest. Review the
profile, guest hooks and [worker task](../.microvm.d/task.md) before launch.
Codex runs without command approvals in Tern. The profile copies the
host Codex login when available. It disables personal GitHub login transfer
and requests the host gateway's HTTP and GitHub listeners. Every process
in the guest can use the gateway's assigned permissions. Review the
[host setup and trust model](https://github.com/dsolsona/microvm-helper/blob/main/docs/agent-proxy.md)
before granting access. Use a fresh worker for the switch from login transfer.

Start the managed gateway on the host first. Run `ap status` and verify
that both listeners are available. Use a guest-compatible `~/.local/bin/ap`
or set `MICROVM_AP` to the absolute path of the trusted binary that started
the daemon. From this checkout, approve the exact worker name and modes
for each launch or reconnect. Keep the approval out of repository files.

```sh
microvm check
microvm config
microvm base
MICROVM_AGENT_PROXY=proxy-dev:http,github microvm run proxy-dev --prompt "$(cat .microvm.d/task.md)"
microvm status proxy-dev
```

The starter prompt checks the baseline and waits for an assignment.
Use ordinary `git` and `gh` with HTTPS remotes inside the guest.
Proxy-aware web clients use the HTTP listener. Direct connections
remain possible and Docker has its own network settings.

New workers go straight to the task without downloading Go modules or
compiling the project during setup. Run `go mod download` then `make check`
for the baseline. The helper reuses compatible bases. Use `microvm base --rebuild` after
changing the [base hook](../.microvm.d/base.sh). A profile with `tern = true`
needs Stencil Tern on the laptop. Other Codex profiles use guest tmux.
Pass the task as an argument so SSH retains interactive stdin.

To reconnect, use the same approval for `codex`, `ssh`, `start` or `setup`.

```sh
MICROVM_AGENT_PROXY=proxy-dev:http,github microvm codex proxy-dev
```

- A worker has its own source snapshot and branch. New host edits, login
  settings and terminal preferences do not update an existing worker.
- Close guest tasks before `microvm collect proxy-dev`. Review the collected
  Git bundle and changes before integrating them. Stop with `microvm stop proxy-dev`.
