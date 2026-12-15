# HTTP and HTTPS

[Operator guide](README.md) · [Complete example](../examples/local.yaml)

Use this mode for clients that support explicit HTTP proxies. The gateway
forwards plain HTTP requests and tunnels HTTPS without installing a CA.

In [version 2](README.md#migrate-two-v1-files), put `listen` and `peer` inside
`http` alongside the policy. Point ordinary proxy clients at this port.
Authenticated CONNECT clients use their own dedicated ports.

## Choose a policy

Keep the [common fields](README.md#configure-the-listener) from the example.
Replace its `http` section to change policy. For instance, permit an apex
domain and its subdomains while excluding one host and a network.

```yaml
http:
  mode: allowlist
  ports: [80, 443]
  allow: [example.com, "*.example.com"]
  deny: [admin.example.com]
  block: [192.0.2.0/24]
```

- `allowlist` needs a nonempty `allow`. Use lowercase ASCII names or literal
  IPv4 addresses. Quote wildcards. `*.example.com` matches subdomains at any
  depth and excludes the apex. Explicit denies win.
- `denylist` permits other destinations. Remove `allow` and provide `deny`
  or `block`. A denied name may still be accessible by another name or IP.
- `allow_all` accepts no `allow` or `deny` entries. Port and network rules
  still apply. Use `block` for additional canonical IPv4 CIDRs in any mode.

Both HTTP and CONNECT can use every listed port. The gateway resolves IPv4
on the host, rejects the request if any answer is prohibited and dials the
first checked IP. It excludes private, loopback, link-local, multicast, shared
and selected special-use ranges. Block any public ranges used by internal
systems, the host or its VPN. IPv6 and upstream proxy chaining are unsupported.

## Connect a client

Start the [example listener](../README.md#try-it-in-two-terminals).
For tools that honor proxy variables, use a dedicated client shell.

```sh
export http_proxy=http://127.0.0.1:3128
export https_proxy="$http_proxy" HTTPS_PROXY="$http_proxy"
export no_proxy='' NO_PROXY=''
curl -q -I https://example.com/
```

The proxy URL uses `http://` even for HTTPS destinations. The TLS handshake
with the website occurs inside the tunnel. If no decision appears, confirm
the tool supports the proxy variables or use the explicit curl example.

CONNECT requires a port and lasts at most one hour. It transports arbitrary
TCP bytes. The gateway cannot inspect encrypted paths, methods or the actual
site identity. A shared hosting endpoint or permitted upload service may
still expose data. Plain HTTP requires absolute URLs. Upgrades are unsupported.
