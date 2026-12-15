# Development handoff

Read this alongside the roadmap. Replace the current checkpoint after each
slice. Keep the next action specific enough for a fresh session to execute.

## Current checkpoint

The standalone HTTP gateway works. The development VM is optional. No cloud
proxy, ap wrapper, Kubernetes, PostgreSQL or MCP implementation exists yet.

- Verified on the laptop with `make check` and the loopback example. Live curl
  returned 403 for denied.invalid and 200 for HTTP example.com. HTTPS CONNECT
  to example.com passed via `make smoke`. See commit 009abf3.
- On 2026-12-15, `microvm base --rebuild` succeeded and `microvm base info`
  confirmed the current 40 GiB generation. The seed verified Go 1.27.5,
  Google Cloud SDK 595.0.0, kubectl 1.37.4, kind 0.33.0, psql 16.16,
  Docker 29.10.2 and Codex 0.167.0. Go, kubectl and kind checksums passed.
- The VM setup hook runs `go mod download`, `go mod verify` and `make check`.
  The first worker launch and guest runtime checks are pending. The seed build
  alone does not validate a worker.
- At first launch run `docker info`, `go version`, `gcloud version`,
  `kubectl version --client`, `kind version` and `psql --version`. Record
  results here. In a fresh checkout use `git log` to identify the baseline.

## Next action

Start roadmap item 2 with a reproducible gcloud experiment. In an opt-in
integration test, create an isolated CLOUDSDK_CONFIG, a disposable CA and a
loopback interception listener with a fake Compute API. Keep upstream calls
local. Use the installed gcloud with credential loading disabled, a per-process
CA bundle and explicit proxy settings. Run

```sh
gcloud compute instances list --project=agent-proxy-test --format=json
```

Assert the CLI parses the fixture, the mock receives only a synthetic token
added by the proxy, and no secret reaches logs. Reject mismatched destinations
before attaching auth. Extend to Storage and a multi-API command on that same
listener. Record the exact test target, observed endpoints and remaining gaps.
Keep the ordinary CONNECT listener transparent. See docs/roadmap.md for the
remaining checks and later milestones.
