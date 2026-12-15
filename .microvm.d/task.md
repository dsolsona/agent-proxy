Implement the next agent-proxy milestone autonomously on the existing worker
branch. PR #3 merged at 91b8a89. Read AGENTS.md, README.md, docs/README.md,
docs/roadmap.md and the end of docs/progress.md. Start with git status -sb,
git log -5 --oneline and make check. Follow repository Go guidelines.

The goal is simple configuration for humans, one daemon, safe defaults and
complete Linux keyring support. Work through these slices in sequence.

1. Verify every daemon secret field in the operator guide can use the
existing keyring source, including local credentials, TLS keys, GitHub App
PEM, cloud and kube tokens and PostgreSQL passwords. Fix any gaps. Reuse
secret-tool and the freedesktop Secret Service. Add an opt-in integration
target with real secret-tool, private dbus-run-session, isolated temporary
HOME/XDG directories, disposable unlocked GNOME Keyring and synthetic data.
Install guest dependencies as needed (libsecret-tools, dbus, gnome-keyring).
Reject existing user sessions in fixtures. Exercise byte preservation, PEM,
rotation at documented boundaries, missing/locked/unavailable service,
timeouts and redacted errors. Never fall back or query a personal keyring.
Document safe provisioning via stdin and headless requirements. Keep file,
env, AWS and GCP compatibility. Keep offline check completely offline.

2. Make minimal YAML work across all six modes. Preserve v1 and v2 behavior
for valid inputs. Use an explicit new version if defaults would weaken strict
validation. Default omitted listen/peer to loopback and the existing mode
ports. Keep explicit overrides and conflict checks. Default HTTP ports 80
and 443 with explicit policy. Hide PostgreSQL port ranges with deterministic
allocation, support explicit ports and connections with host, database, user,
password source, upstream port default 5432. Keep verified TLS and CA options,
support DNS with validated pinned dialing and hostname verification. Reject
ambiguous settings. Provide ap config show --effective with redacted settings
and no secret lookups. Keep explicit GitHub grants and kube RBAC. Never
infer elevated permissions or import a personal kubeconfig blindly.

3. Implement ap init, start, status and stop for one managed local daemon
alongside agent-proxy serve. Generate local auth and scoped certificates
for enabled modes, with explicit overrides and an option for keyring-backed
generated daemon secrets. No automatic system trust changes. Separate private
operator state from provisioned client material. Keep host credentials out
of client state, argv, output, Git and logs. Use private permissions,
idempotent non-destructive initialization, authenticated local lifecycle
control, readiness, rollback, safe stale state handling and bounded shutdown.

4. Preserve ap connect, connections and disconnect. Add ap psql staging to
run stock psql with the correct local credentials, release only resources
owned by that invocation and preserve concurrent users and existing listeners.
Support ap kubectl staging get pods with provisioned client settings. Existing
ap git, gh and gcloud should work from provisioned settings without manual
environment plumbing. Preserve streams, signals, exit statuses and isolation.

5. Update examples, migration guide, CLI help, agent skill and roadmap. Verify
fresh setup, repeat setup, failure and cleanup. Add focused negative tests.
Run make check, uncached race tests, keyring and all five integration suites
sequentially per docs/development.md. Standard guest dependency downloads
and Docker fixture pulls are allowed. Use only synthetic identities. Review
the final diff for scope, security, correctness, efficiency and overclaims.

Commit tested milestones locally with docs/progress.md and exact evidence.
If blocked, document the reproducer and continue independent work. No real
accounts, personal credentials, host changes, publication, merge or live
provider tests. Do not use worker logins for development or tests. Leave a
clean handoff with remaining risks and commit IDs. Stop after verification.
