# Delivery plan

## Managed local setup

[Version 3 and managed setup](README.md#migrate-to-version-3) add
loopback defaults, verified PostgreSQL hostname connections, offline
effective settings and one local daemon. Provisioned tools include
psql and kubectl. Linux Secret Service verification uses a disposable
private bus. See [the handoff](progress.md) for exact results.
Future work includes in-place policy updates, certificate renewal and
testing additional Secret Service implementations. Keep live provider
trials separately authorized.

## Unified daemon

The [one daemon plan](superpowers/plans/2026-12-15-unified-daemon.md)
is implemented. Version 2 combines up to six independent listeners with
shared secret sources. Version 1 uses the same supervisor. See the
[migration guide](README.md#migrate-two-v1-files) and [verification notes](progress.md).
Keep offline and disposable integration checks as release gates. Live App
and provider validation still require specific authorization.

## Capability history and backlog

A milestone is complete when its checks pass and the working
example and limitations are documented. Keep changes local.

1. **HTTP and HTTPS.** Validate YAML, enforce peer, domain, port and IP rules,
   proxy ordinary HTTP and CONNECT, audit decisions. In-memory and live loopback checks passed
   with curl (HTTP 403 denial, HTTP 200 forwarding and HTTPS CONNECT). Standalone releases
   require no VM. Defer microvm-helper integration to a separate project phase.
2. **gcloud compatibility experiment.** Use a disposable CA and fake upstream
   with stock gcloud, local proxy authentication, cloud credentials disabled and trust scoped to the child. Prove
   Compute, Storage and a multi-API command through one interception port.
   Check CONNECT, SNI, authority and upstream TLS identity together. Reject
   unknown services, credential minting, mismatches and redirects to other
   origins. Test streaming and document unsupported transports before claiming
   broad coverage. Then add host token refresh with a dedicated identity.
3. **kubectl.** Generate a credential-free client kubeconfig. Require local mutual TLS
   and bind each named context to host RBAC. Strip caller auth and impersonation. Test discovery,
   watches and streaming against a disposable cluster.
4. **PostgreSQL.** Host control API authorizes named resources per client.
   ap connect staging opens a client-specific host listener idempotently.
   ap connections lists it. ap disconnect staging closes it and active sessions.
   Bare disconnect selects the sole listener or fails on ambiguity. Support
   configured ports or stable assignments from a reserved range, optional always-on, 15m default idle
   after last session and cleanup on gateway shutdown. Test concurrent connects,
   expiry, role enforcement, upstream TLS and lazy secret lookup with psql.
   Introduce file, environment, keyring and cloud secret sources as needed.
5. **MCP.** Aggregate assigned servers, namespace tools and check both listing
   and direct invocation. Deny other methods by default. Test pagination and
   direct calls to unlisted tools.
6. **GitHub (experimental).** The loopback gateway verifies an App grant
   or a v3 host gh login or personal token before startup and on refresh.
   Personal identities and repositories stay pinned for the process lifetime.
   Recheck the selected repository on each authorized personal operation.
   Isolated Git and gh checks cover read-only denials, pushes across renewal
   and same-repository PR creation. See [setup and limits](github.md).
   Additional gh versions need document review. Live GitHub and provider
   checks require separate approval and disposable least-privilege access.
7. **Later.** AWS single-port interception with service and region validation
   before SigV4, MySQL, time-limited approvals and richer policy as needed.

The ap wrapper configures stock clients and preserves streams, signals and
exit status. No per-API ports or custom database tunnel. Keep the control plane
local. Do not introduce a remote identity service.
