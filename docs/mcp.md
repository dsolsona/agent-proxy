# MCP tool access

[Operator guide](README.md) · [Complete example](../examples/mcp.yaml)

Use one local endpoint to expose selected tools from trusted local backends.
Run `make test-mcp` with Docker to exercise a Python SDK client and two
disposable servers. For your own services, first confirm that each backend
serves stateless MCP at `/mcp` on its configured loopback port.

For a [combined gateway](README.md#resolve-host-secrets), put `listen` and
`peer` under `mcp` and use `token: {file: .local/mcp-client}` or another
supported source. The daemon reads this local bearer token at startup.
Keep backend addresses distinct from every gateway port on loopback.

## Configure and run

The example allows `lookup` on `docs` and `notes`, listening on ports 8101
and 8102 respectively. Replace those addresses and tool names with the
ones you intend to expose. Use 1–16 backends. Each needs a nonempty list
of distinct tool names. Keep backend ports inaccessible to untrusted clients.

```sh
umask 077
mkdir -p .local
cp -n examples/mcp.yaml .local/mcp.yaml
# Generate once per client. Restart the gateway after rotation.
openssl rand -hex 32 > .local/mcp-client
bin/agent-proxy check -config .local/mcp.yaml
bin/agent-proxy serve -config .local/mcp.yaml
```

## Connect and verify

Configure the client for Streamable HTTP at `http://127.0.0.1:3133/mcp`
with `Authorization: Bearer <client-token>`. Use its secret mechanism to
supply the contents of the assigned token file. The token must be at least
32 bytes after trimming whitespace. Keep this cleartext hop on trusted loopback.

The following Bash check lists tools without putting the token in curl's
arguments. Run in the directory containing the client copy of `mcp-client`.

```bash
curl -qfsS --noproxy '*' -H @- -H 'Content-Type: application/json' \
  --data '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}' \
  http://127.0.0.1:3133/mcp <<EOF
Authorization: Bearer $(cat mcp-client)
EOF
```

With the example backends you should see `docs__lookup` and `notes__lookup`.
The gateway checks each invocation against both the assignment and the
current backend catalog. The backend validates arguments and controls effects.
Treat tool descriptions and results as untrusted.

This preview implements [MCP 2025-06-18](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports)
initialization and [tool operations](https://modelcontextprotocol.io/specification/2025-06-18/server/tools)
with JSON responses. No browser Origin, SSE or stateful sessions. A 403 can
mean wrong Host (use the exact IPv4 address), path, Origin or bearer token.
Check JSON-RPC errors even on HTTP 200. The gateway walks up to 32 pages
per backend and returns 32 names per page. Listings are rebuilt on each request.
