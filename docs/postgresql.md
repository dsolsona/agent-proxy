# PostgreSQL with psql

[Operator guide](README.md) · [Complete example](../examples/postgres.yaml)

Use `ap connect` to open a local port for a named database. The control port
manages listeners. Point psql at the returned data port. To try this without
a real database, run `make test-postgres` with Docker.

For [version 2](README.md#migrate-two-v1-files), move `listen` and `peer` into
`postgres`. Use sources for `control`, `password` and each resource's `secret`.
For example, use `secret: {env: DB_PASSWORD}`. Upstream password files must
contain the exact password including any intentional spaces or final LF.
The same applies to piped keyring output. The 64 KiB limit includes that LF.
Control and data ports both enforce the configured peer address before
accepting local credentials. All assigned
ports must be unique even if `ap connect` has yet to open them.

## Prepare the gateway

Use a private account and a separate control port, data ports and secrets per
client. Run the gateway without any `PG`-prefixed environment variables.
The upstream connection fails closed if those variables are present.

```sh
umask 077
mkdir -p .local
cp -n examples/postgres.yaml .local/postgres.yaml
openssl rand -hex 32 > .local/control
openssl rand -hex 32 > .local/client-password
```

Edit `resources.staging` under `postgres`. Set the server IPv4 address and
port, database and least-privileged role. The example expects `reader` on
`app`. Resource names, roles and databases accept 1–63 lowercase letters,
digits or hyphens. PostgreSQL enforces SQL permissions.

- Put the server CA in `.local/postgres.pem`. The gateway verifies the
  upstream certificate against the configured IP.
- Provide the upstream password in `.local/upstream` or replace `secret`
  with `env: DB_PASSWORD`. The gateway reads it for each authenticated session.
- Share only the **two local files** generated above with the assigned client.
  They must be distinct and at least 32 bytes each. Restart after rotating them.

```sh
bin/agent-proxy check -config .local/postgres.yaml
bin/agent-proxy serve -config .local/postgres.yaml
```

## Open, query and close

In a trusted client shell with `ap` and `psql` on PATH, run from the directory
containing the two client files. Use a dedicated listener for this example.

```sh
export AP_CONTROL=127.0.0.1:3132 AP_TOKEN="$PWD/control"
ap connections
port=$(ap connect staging) && ap connections
```

Expect a line such as `staging 127.0.0.1:15432`. Repeating `connect` returns
the active port. The following example uses the local password only for psql.

```sh
PGPASSWORD="$(cat client-password)" psql -X -w \
  "host=127.0.0.1 port=${port:?connect first} user=reader dbname=app sslmode=disable" \
  -c 'SELECT current_user, current_database()'
ap disconnect staging
```

The example should return `reader` and `app`. The client hop sends the local
password in cleartext, so restrict it to trusted loopback. The gateway uses
TLS to PostgreSQL. Use protocol 3.0 and avoid extra startup options.
Printable application names up to 63 bytes and UTF8, UTF-8 and LATIN1
encodings are supported.

## Manage listeners

- `first` and `last` reserve a range. The gateway assigns ports in sorted
  resource order, skipping the control port and explicit resource `port` values.
  A busy port fails closed. Use explicit ports to keep assignments stable
  across edits. Stop reconnecting clients and rotate passwords when remapping.
- Set `idle: 15m` at the postgres level to use the default timeout. It applies
  while there are no active sockets. A resource with `always: true` opens at
  startup and stays open until explicitly disconnected.
- `ap disconnect` without a name requires exactly one active listener.
  Disconnect closes active sessions. Confirm ownership before closing a
  shared listener. There is no query cancellation channel. Configure server
  statement timeouts because a query can continue after the socket closes.

## Temporary access

After provisioning, run `ap psql staging` interactively or supply input
and formatting flags such as `-Atc 'select current_user'`, `-f` or `-v`.
The wrapper disables startup files and password prompts, filters PG settings
and supplies a scoped local password file through an unlinked descriptor.
Connection overrides and positional database names are unsupported.
For legacy control settings also set AP_DB_PASSWORD to the local password
file path. Never use the upstream database password.

The wrapper forwards INT, TERM, HUP and QUIT to psql and returns the
child exit code, or 128 plus the signal number for signal termination.
Each invocation holds a control connection until psql exits. The gateway
releases a temporary listener after the final holder and database session
leave. Explicit connect, pre-existing and always-on listeners retain their
normal lifecycle. Explicit disconnect still terminates all sessions.
