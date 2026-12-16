# Working on agent-proxy

Build a standalone local gateway for AI agents. Keep VM integration optional. Read
README.md, docs/progress.md and docs/roadmap.md before picking up work. Preserve the stock CLI
experience and keep upstream credentials on the host.

## Work independently

- Start with git status -sb and git log -5 --oneline. Reconcile docs/progress.md
  with the current branch. Resume the first unfinished acceptance check.
  Preserve unrelated changes. Choose small reversible defaults and record decisions.
- Complete a working slice including negative tests, example config and docs.
  Run make check and git diff --check. Commit coherent verified changes locally.
  Include docs/progress.md in each milestone commit. Record what passed,
  what remains unverified, blockers and the next command or test. Update
  docs/roadmap.md when priorities, scope or acceptance criteria change.
  Refresh this file when workflows or standing decisions change.
- Continue with independent work when an external dependency is unavailable.
  Report exactly what ran. Never claim that mocks prove live compatibility.
- Leave publishing, real credentials, paid cloud calls and changes to host
  networking or sibling repositories to explicit user authorization. Inside
  a worker use only disposable local services. Keep commits on its task branch.

In a proxy-enabled microVM, use ordinary `git` and `gh` through the installed
wrappers with HTTPS remotes. Never transfer personal GitHub credentials
or bypass a denied operation. Use synthetic credentials for tests.

## Go

- Target go.mod. Use the modern Go guidelines skill when available. Prefer the
  standard library, short packages, explicit dependencies and idiomatic errors.
  Avoid frameworks, speculative interfaces and new dependencies without a reason.
  In guests without the skill, run the pinned CLI before Go edits with
  `go run github.com/JetBrains/go-modern-guidelines@v0.1.1 list --go-version 1.27`.
- Keep cmd thin. Validate strict YAML at startup. Reject ambiguous settings.
  Keep example files executable with the config checker.
- Focus tests on observable contracts and security boundaries. Exercise allowed
  and denied requests, failure and cleanup. Use local fakes and deterministic
  in-memory transports. Keep live integration tests opt-in. Run the race detector.

## Trust boundaries

- Treat every client byte as untrusted, including client options and headers.
  Authorize at the proxy. Keep the default listener on loopback. Never treat
  a wrapper, source IP or audit label as proof of client identity.
- Check destinations before dialing. Dial exactly the validated IP. Never use
  ambient proxies, silently fall back to direct access or follow redirects with
  credentials. Separate ordinary tunnels from authenticated cloud traffic.
- Log decisions without URLs, queries, headers, payloads, secrets or raw network
  errors. Keep private keys, local config and generated state out of Git.

## Local acceptance

- Verify v1, combined v2 and minimal v3 offline. Prepare modules with
  go mod download before make check on a fresh guest. Keep credentials
  on the trusted side. Preserve independent listener policies, atomic startup,
  shared shutdown and per-consumer secret rotation. Test the real subprocess
  and all six handlers without live accounts. See docs/development.md.
- Run `make test-keyring` outside any existing session, then
  `make test-github`, `make test-cloud`, `make test-kube`, `make test-postgres` and
  `make test-mcp` sequentially for the opt-in local suite. Use guest Docker
  for GitHub and the latter three. Run PostgreSQL under umask 022.
  Keep SDK state, tokens and CAs disposable. The separate `make smoke` target uses public example.com.
- Keep each authenticated mode on a dedicated loopback listener. Maintain
  one policy per client trust boundary. Validate every examples/*.yaml via
  make check. Document supported transports and secret ownership in README.md.

- Authenticate local gcloud CONNECT with a dedicated proxy password and
  kubectl with a pinned client certificate. Preserve credential-free
  kubeconfig output. Keep fixture caches and database storage disposable.

- Run `make test-github` with local Linux Docker, Git, gh, OpenSSL and socat.
  Keep the client network disabled and mount only the test relay and client
  files. Never use the worker login in tests. Review every GraphQL document
  and its variables when changing gh versions. Keep live App checks opt-in.

- Use temporary HOME and XDG directories in managed tests. Keep operator
  state private. Provision only client material. Never use a personal bus,
  desktop keyring, kubeconfig or provider login in a fixture.
