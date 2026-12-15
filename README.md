# agent-proxy

A local gateway for agents in Firecracker workers. The first implementation
forwards HTTP and tunnels HTTPS with CONNECT. It runs one process per worker,
with one YAML policy and an exact IPv4 peer check. It runs in the foreground
and writes JSON decision logs to stderr.

**Status** — Development preview. Use the loopback example for evaluation.
Worker firewall integration and live network verification are pending. Cloud
authentication, kubectl, databases and MCP are planned in [the roadmap](docs/roadmap.md).

## Try it

Use Go 1.27.1 or newer. The race detector requires a supported platform and C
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

## Firecracker deployment checklist

This repo makes no host firewall changes. The existing microvm-helper default
permits direct internet access and rejects new guest connections to the host.
**Setting proxy variables alone leaves direct egress available.**

1. Assign a worker its own gateway listener and set `peer` to its guest IPv4
   address. Use the actual allocated pair. The worker label is for logging.
2. In the launcher, before guest startup, restrict incoming traffic by TAP,
   source IP, destination gateway and TCP port. Reject other worker-initiated
   host connections and direct forwarding including DNS, UDP and IPv6. Preserve
   replies for host management traffic. Keep these restrictions active on
   proxy failure. An IP check alone cannot establish worker identity.
3. Set HTTP_PROXY, HTTPS_PROXY and lowercase equivalents to the gateway's
   HTTP URL inside the guest. Keep host secrets out of the guest.
4. Verify allowed and denied requests, cross-worker rejection, direct egress
   failure with proxy variables removed and failure after stopping the proxy.
   Tear down the listener before releasing the worker's network slot.

## Development

`make fmt` formats Go files. `make check` builds, runs race tests, checks
formatting, runs vet and validates the example. Tests use in-memory connections
and a fake resolver. They require no live services. See [AGENTS.md](AGENTS.md)
for development conventions.
