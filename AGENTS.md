# Working on agent-proxy

Build a small local gateway for untrusted agents in Firecracker workers. Read
README.md and docs/roadmap.md before picking up work. Preserve the stock CLI
experience and keep upstream credentials on the host.

## Work independently

- Start with git status and the first unfinished acceptance check in the roadmap.
  Preserve unrelated changes. Choose small reversible defaults and record decisions.
- Complete a working slice including negative tests, example config and docs.
  Run make check and git diff --check. Commit coherent verified changes locally.
  Update the roadmap with any unverified behavior and the next concrete test.
- Continue with independent work when an external dependency is unavailable.
  Report exactly what ran. Never claim that mocks prove live compatibility.
- Leave publishing, real credentials, paid cloud calls and changes to host
  networking or sibling repositories to explicit user authorization.

## Go

- Target go.mod. Use the modern Go guidelines skill when available. Prefer the
  standard library, short packages, explicit dependencies and idiomatic errors.
  Avoid frameworks, speculative interfaces and new dependencies without a reason.
- Keep cmd thin. Validate strict YAML at startup. Reject ambiguous settings.
  Keep example files executable with the config checker.
- Focus tests on observable contracts and security boundaries. Exercise allowed
  and denied requests, failure and cleanup. Use local fakes and deterministic
  in-memory transports. Keep live integration tests opt-in. Run the race detector.

## Trust boundaries

- Treat every guest byte as untrusted, including client options and headers.
  Authorize on the host. Bind each worker to its assigned interface and peer
  through host firewall policy. Never treat the wrapper as enforcement.
- Check destinations before dialing. Dial exactly the validated IP. Never use
  ambient proxies, silently fall back to direct access or follow redirects with
  credentials. Separate ordinary tunnels from authenticated cloud traffic.
- Log decisions without URLs, queries, headers, payloads, secrets or raw network
  errors. Keep private keys, local config and generated state out of Git.
