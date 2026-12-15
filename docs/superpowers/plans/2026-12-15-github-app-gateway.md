# GitHub App gateway implementation plan

**Assignment for the VM agent.** Implement this feature on the worker's task branch. Use this document as the task prompt in place of the older generic milestone list. Read the repository's AGENTS.md, README.md, docs/progress.md and docs/roadmap.md first. If available, use the executing-plans skill. Work through the checkboxes in order. This handoff authorizes local development with disposable fixtures only. Keep commits local unless the user separately authorizes publication.

**Goal.** An agent can fetch, pull, push, read issues and open or inspect pull requests using the installed Git and GitHub CLI. The agent machine never receives a real GitHub credential. The operator chooses repositories and a subset of the App's permissions in YAML. A mismatched grant prevents startup.

**Architecture.** Run one dedicated HTTPS interception proxy per client trust boundary on the trusted machine. Stock clients use their normal github.com URLs. The proxy validates the intended destination, authenticates to GitHub as a single repository-owner App installation, and injects an installation token on the upstream leg. The installation and GitHub permissions provide the authorization model. No custom branch or role policy language.

**Stack.** Go as pinned by go.mod, existing strict YAML config, net/http, crypto/tls, crypto/rsa, encoding/json/v2 where supported, stock Git and gh. Follow the modern Go guidelines for this checkout. This document contains the design and acceptance criteria.

## 1. Start from the right checkout

- [ ] Run `git status -sb`, `git log -8 --oneline`, `git branch -a`, `git --version`, `gh --version` and `go version`. Preserve local work.
- [ ] Check for `cmd/ap`, `internal/cloud` and the authenticated CONNECT changes from PR #1. At handoff the laptop's main branch contains only the HTTP implementation. The VM's `codex/agent-proxy` reached `bd5ef4d`, including `f245a45` for authenticated CONNECT. Use a checkout containing those changes or their merged equivalents. A new VM cloned from laptop main may lack them. Do not rewrite PR #1 or silently start a second implementation. If absent, locate the reviewed base or report the missing prerequisite. Independent fixture and config work can proceed.
- [ ] Run `make check` and record the baseline. Inspect `cmd/agent-proxy/main.go`, `cmd/ap/main.go`, `internal/config`, `internal/cloud` and their tests. Preserve the latest authentication and TLS checks. Do not copy the older unauthenticated cloud prototype.
- [ ] **Separate development credentials from test credentials.** The current development profile enables `github_auth = true`. That worker already has a real login. Never use it in tests. Run clients in a clean, unprivileged container or separate VM with only fixture files mounted, no host home, SSH agent, Docker socket or cloud credentials. Run the proxy and fake GitHub on the trusted side. Keep signing keys and upstream tokens outside the client filesystem and environment. Do not change the operator's live login or worker profile. A real agent deployment must disable login transfer before creating a fresh agent VM.

## 2. Operator and client contract

The operator registers a private GitHub App, disables webhooks if unused, installs it on **selected repositories**, grants only the permissions needed, and records the App ID, installation ID and private key. Use one owner per installation. No OAuth browser flow, callback server, developer PAT or SSH key forwarding.

Proposed `examples/github.yaml` for development, using placeholder IDs and paths only:

```yaml
version: 1
worker: coding
listen: 127.0.0.1:3134
peer: 127.0.0.1
github:
  cert: .local/github-server.pem
  key: .local/github-server.key
  client_token: .local/github-client
  app_id: 123456
  installation_id: 789012
  private_key:
    file: .local/github-app.pem
  repositories:
    - dsolsona/agent-proxy
  permissions:
    contents: write
    pull_requests: write
    issues: read
```

The certificate and key are for the proxy's client-facing TLS connection. The App private key signs JWTs. They are distinct. Provision a dedicated CA and a fixed server certificate with exactly `github.com` and `api.github.com` DNS SANs. Keep CA signing material offline. The client receives only the public CA and a revocable proxy-local authorization secret scoped to one listener. Reuse the authenticated cloud CONNECT mechanism and its client secret conventions where applicable. A stolen local secret still grants use of this listener.

Use loopback for same-host development. For separated clients, use the existing authenticated loopback endpoint over a protected transport or isolated test network with equivalent controls. Document and test one concrete deployment path, e.g. an operator-established encrypted forward with the client endpoint on guest loopback. Never expose a plaintext reusable CONNECT credential on a shared network. Do not silently widen a loopback-only listener. Firecracker networking changes are outside this assignment.

The example permits pushes and PR writes to the named repository wherever GitHub permits them. **It does not enforce branch ownership, prohibit force pushes or guarantee that merges are impossible.** Configure GitHub rulesets separately and keep the App off bypass lists. Review CI triggers and workflow secret exposure before allowing writes. Never imply read isolation between branches of one repository.

### User experience

Provide `ap git …` and `ap gh …` as thin launchers, plus documented shell configuration that lets agents type ordinary `git` and `gh` commands. Prefer process-scoped settings or shell functions over changing global Git configuration. Preserve argv, stdin, stdout, stderr, signals and exit status. Ensure Git spawned by gh inherits the same settings.

```sh
ap git clone https://github.com/dsolsona/agent-proxy.git
cd agent-proxy
ap git switch -c codex/example
# After a local commit
ap git push -u origin HEAD
ap gh issue list --repo dsolsona/agent-proxy
ap gh pr create --repo dsolsona/agent-proxy --head codex/example --base main --title Example --body 'Test change'
ap gh pr view 1 --repo dsolsona/agent-proxy
```

For optional shell integration, use functions that invoke the absolute path to ap and pass through "$@". Confirm the wrapper resolves the actual binaries without recursion. The command examples describe the target experience. Exercise writes only against the disposable local fixture. Explicit HTTPS remotes are the MVP. Preserve local Git operations and document SSH-to-HTTPS URL rewriting as optional. Never fall back to ambient SSH credentials.

### Delivery priority

First demonstrate one vertical slice with a file-backed App key, one repository, a real Git push and a stock gh PR creation against fixtures. Then complete the read paths, negative tests, environment source and remaining command matrix. Keep the keyring and two secret-manager adapters separable follow-up commits behind the same resolver contract. Do not let optional provider tooling block the Git and gh demonstration. Document missing providers as incomplete until verified.

## 3. Boundaries and key trade-offs

**Repository scope has two layers.** Request a token narrowed to exactly the configured repositories and permissions. Independently validate the target of each Git or API request. Public repositories and cross-repository API queries mean that a scoped token alone cannot enforce a universal read allowlist. Unknown destinations and unsupported operations fail closed. If the agent has separate network egress, including the existing generic proxy's GitHub allow rules, it can still reach public content independently. Document this deployment boundary.

**Compatibility is measured by successful stock commands.** Full `gh *` parity is a direction. Installation identities cannot perform every operation available to a human. Start with Git smart HTTPS, repository REST endpoints and the GraphQL operations actually needed by the command matrix. Avoid a configurable operation DSL, general GraphQL authorization engine or blanket forwarding of `POST /graphql`. Return clear unsupported-operation errors. No rebinding to a personal account.

**Keep the proxy simple.** The host can hold a signing key and short-lived tokens. No separate broker daemon, policy database, persistent token cache or per-repository listener. Reuse existing infrastructure only where its security properties match.

## 4. Implementation sequence

For each task, write the named failing tests, verify the intended failure, implement the slice, rerun targeted tests and `make check`, then run `git diff --check`. Update docs/progress.md with the result, gaps and next command. Commit coherent changes locally. Adapt proposed file names to the actual worker branch.

### A. Prove stock-client behavior before settling routes

- [ ] Add an opt-in `make test-github` target backed by `integration/github/`. Use a local TLS server with a disposable CA, temporary bare Git repository and `git http-backend` for real protocol traffic. Fake the installation, REST and GraphQL APIs. No internet, account or paid service is required at test time. Bind fixture routes through test-only dependency injection. Production must have no upstream URL override.
- [ ] Record sanitized method, authority, route template and operation signatures for the commands in section 5. Identify any preliminary viewer, repository, pagination or default-branch discovery requests. Check whether the installed gh honors HTTPS_PROXY, custom CA trust and a non-secret placeholder GH_TOKEN for both REST and GraphQL. Keep fixture bodies synthetic and ephemeral.
- [ ] Establish a failing baseline for an unconfigured repo, an unauthenticated CONNECT and a permitted write. If gh requires user-only semantics, document exactly which call failed and try an explicit repository, head and base before introducing adapters. Do not fabricate a user identity.

### B. Strict config and host-only key resolution

- [ ] Add `GitHub *GitHub` as a mutually exclusive gateway mode in `internal/config/config.go`. Put validation and secret reference types in `internal/config/github.go`. Keep `agent-proxy check -config …` fully offline, suitable for examples with absent credentials. Validate listen/peer, required paths, positive IDs, one owner, 1–500 unique explicit owner/repo names, and a nonempty supported permissions map. Reject wildcards, duplicates after case folding, ambiguous names, unknown keys and invalid permission levels.
- [ ] Limit initial permission keys to `contents`, `pull_requests`, `issues`, `checks` and `actions`. Support read/write for the first three and read for the last two. GitHub may include implicit metadata read. Never silently add broader privileges.
- [ ] Implement a shared host-side PEM resolver in `internal/secrets`. Accept exactly one source under `private_key`: `file`, `env` (variable name), `keyring` (service/account), `aws_secrets_manager` (secret ID/region) or `gcp_secret_manager` (project/secret/version). Deliver file and environment first. Use a platform keyring adapter and host-installed provider CLIs or existing provider libraries for the rest. Missing providers fail explicitly when selected.
- [ ] For helpers, use fixed executable names resolved from trusted host paths, argument arrays, validated identifiers, timeouts, bounded stdout and sanitized errors. Never invoke a shell or send PEM data through argv. Use host identities only. Accept PKCS#1 or PKCS#8 RSA PEM. Exercise success with generated keys, fake provider results, missing source, non-RSA key, conflicting fields and invalid PEM. Tests must never use real keyrings or cloud accounts.

### C. Mint and verify installation tokens before serving

- [ ] Implement `internal/githubapp/tokens.go` with a small `Token(context.Context) (string, error)` source, an injectable clock and a fixed-origin HTTP transport. Load the host key on refresh. Sign an RS256 App JWT with a string issuer from the configured App ID, issued 60 seconds in the past, expiry nine minutes from now. Never accept client claims. Verify the fake server checks signature, issuer and timestamps.
- [ ] Request `POST https://api.github.com/app/installations/{installation_id}/access_tokens` with the App JWT. Send both `repositories` (short names only) and `permissions` explicitly. Never issue an unrestricted discovery token. Refuse enterprise-wide installation modes that cannot be narrowed.
- [ ] Before exposing the listener, verify the returned token is nonempty, expiry valid and effective permissions match the request apart from implicit metadata read. Verify the full set of owner/name pairs and stable IDs with `GET /installation/repositories` using the candidate token. Page through the fixed endpoint with bounded numeric pagination, ignoring any untrusted next URL. Reject missing, extra, renamed or wrong-owner repos. Pin the validated IDs across refreshes and reject unexpected remapping.
- [ ] On a refused grant, fail startup with a useful sanitized error identifying the configuration field and response class. No silent downgrade, broader fallback or partial service. Keep `check` offline and document that `serve` performs online grant validation. Verify both paths with local fixtures.
- [ ] Cache verified tokens in process memory only until five minutes before the returned expiry. Coalesce concurrent refreshes, use bounded timeouts and fail closed on failed validation. Invalidate a rejected token on upstream 401. Do not replay writes or partially streamed bodies. Handle 403, 429 and rate limits without a refresh storm. Test one mint under concurrency, rotation, revocation, wrong permissions, wrong owner, missing repo, excessive grants and expiry.

### D. Dedicated interception endpoint and client setup

- [ ] Wire `githubapp.New` into `cmd/agent-proxy/main.go` alongside the other handlers, preserving the outer peer check. Keep startup grant validation in the serving path. Load and validate the server certificate and proxy client secret before listening. Reuse or extract the authenticated CONNECT plumbing from `internal/cloud` with cloud regression tests. Keep GitHub routing and token handling separate from GCP's method and service restrictions.
- [ ] Allow only CONNECT to `github.com:443` or `api.github.com:443`. Authenticate the local client before TLS termination. Reject absent or unequal SNI, Host and CONNECT authority, non-origin request targets, userinfo, unexpected ports, nested tunnels and upgrades. Validate each inner request. Negotiate HTTP/1.1 initially and explicitly close after each response if reusing the single-request cloud tunnel.
- [ ] Dial fixed upstream hosts only. Resolve on the proxy, check all usable answers against the existing public-address policy, dial a checked address and verify the original DNS name using normal upstream roots. Disable ambient proxies. Reject redirects rather than forwarding credentials or signed download URLs. Preserve legitimate 304 and rate-limit responses. Set deadlines, cancellation and bounded headers.
- [ ] Construct new outbound requests with a small header allowlist. Handle Git-Protocol, content type, accept, GitHub API version, user agent, conditional requests and necessary pagination. Reject credential-bearing query parameters. Strip client authorization, proxy credentials, cookies, forwarding headers, trailers and hop-by-hop headers. Add upstream credentials only after validation. Never return auth material, cookies, internal token responses or raw upstream diagnostics to the guest.
- [ ] Extend `cmd/ap` using the existing exec path. Preserve ordinary subcommands and exit codes. Use the existing proxy/client secret configuration contract, isolated GH_CONFIG_DIR, non-secret GH_TOKEN placeholder, a scoped CA bundle, disabled update checks, explicit proxy routing and cleared bypass variables. For Git disable interactive prompting and inherited credential helpers, set scoped proxy and CA settings, and disable automatic redirects. Never put secret values in process arguments, persisted remote URLs or tracked files. Clear inherited GitHub tokens and debug tracing. Test settings with fake child processes and real clients.
- [ ] Exercise denied CONNECT, mismatched SNI, upstream wrong-host and untrusted certificates, ambient proxy variables, redirects, timeouts, request smuggling ambiguities and denied requests reaching neither token issuance nor upstream data routes. Test all applicable cases against both Git and API traffic.

### E. Git smart HTTPS

- [ ] In `internal/githubapp/git.go` parse the escaped path exactly once. Accept only the two-segment configured repository identifier with optional conventional .git suffix followed by an approved smart HTTP endpoint. Reject ambiguous suffixes, encoded separators, backslashes, dot segments, repeated delimiters and unexpected query parameters. Normalize owner and repo case consistently with config.
- [ ] Allow discovery GET `/OWNER/REPO.git/info/refs?service=git-upload-pack` and POST `/OWNER/REPO.git/git-upload-pack` with contents read or write. The equivalent `git-receive-pack` routes require contents write. Require matching media types for POST. Inject HTTP Basic credentials with username `x-access-token` and the installation token as password. Do not parse Git commits or implement a branch filter.
- [ ] Stream request and response bodies with backpressure. Support Git protocol v2 negotiation, chunked bodies and Expect: 100-continue. Do not reuse a bodyless GET-only cloud handler. Exercise a push larger than Git's small-body buffer, cancellation, rejection by the origin and a second push after rotation. Verify the bare repository's resulting commit IDs.
- [ ] Deny an unlisted public or private repository before forwarding. Test owner-prefix and repo-suffix lookalikes, wrong service, malformed query and write under read-only grant. Submodule requests must pass the same per-repository checks. Git LFS, native SSH, packages and release assets are deferred.

### F. GitHub CLI and API

- [ ] In `internal/githubapp/api.go` implement fixed REST route shapes for repository metadata, issue list/detail, pull list/detail and PR creation. Use `Authorization: Bearer` with the same validated token source. Scope every route to an exact configured owner/repo. Validate URL components and reject method overrides. Permit only query parameters and request fields needed by the tested operations. Limit JSON bodies and reject duplicate keys. Preserve pagination links only for validated same-origin routes.
- [ ] For PR creation, allow a local branch head and base within that repo. Reject cross-repository head selectors and fork creation. Let GitHub enforce the granted permissions and repository rules. Do not allow arbitrary app, installation, token, organization, user, search, administration, workflow or Git reference API endpoints.
- [ ] Implement `internal/githubapp/graphql.go` for the actual command fixtures. Accept only known, reviewed operation documents with typed variables. Prefer fixed server-owned queries or exact document matches with validated arguments. Never authorize by operation name, substring or regex alone. Resolve repository node IDs from trusted GitHub metadata for the configured repos, validate any node IDs used by mutations, and reject unrelated IDs, batched requests, extra operations, fragments or aliases outside the approved documents. Deny unknown shapes with a useful compatibility error.
- [ ] If a command needs a harmless repository lookup, support the smallest verified request. If the App cannot satisfy a required user-only operation, report that command as unsupported. Avoid implying a synthetic viewer is a real user. Test nested second-repository queries, changed document with the same operation name, pagination and attempts to call the token endpoint.
- [ ] Capture only worker label, normalized repository when known, operation category, decision, status, duration and safe reason codes. Confirm logs, traces, client-visible headers, errors and Git config contain none of the fixture secrets. Do not log queries, bodies, raw paths, private keys, JWTs, token responses or subprocess output.

## 5. Release checks

Treat these rows as acceptance tests. Keep the production endpoint fixed. All write tests operate on local fixtures and synthetic identities.

| Client or boundary | Required proof |
|---|---|
| Git local operations | `status`, `diff` and `commit` preserve normal behavior without contacting the gateway |
| Git read | Clone, ls-remote, fetch, and pull --ff-only reflect a new upstream commit |
| Git write | Push a branch, push again after token renewal, compare both remote SHAs |
| gh REST | `gh api repos/OWNER/REPO`, list issues, exercise pagination and permission denial |
| gh stock commands | `gh issue list/view`, `gh pr list/view/create` with explicit repo and noninteractive flags. Verify returned data and the recorded PR head/base |
| Isolation | Clean client filesystem, no real GitHub login, no access to App key or token files. Browser login, credential prompts and direct network fallback are absent |
| App grant | A configuration requesting excess permissions or another owner's repo exits before binding. Invalid refresh never widens access |
| Boundaries | Unlisted repo denied across Git, REST and GraphQL. Unknown host, bad client auth, redirect, invalid TLS and unsupported query all fail closed |
| Regression | Existing HTTP, GCP, Kubernetes, PostgreSQL and MCP tests remain green on the chosen base |

- [ ] Add `make test-github` to the opt-in integration suite. Use temporary paths, dynamic ports and cleanup on success, failure and cancellation. Avoid real account state. Run `make check`, `go test -race -count=1 ./...`, `make test-github` and `git diff --check`. Run existing opt-in suites sequentially where available. Skip public `make smoke` during offline testing.
- [ ] Document setup from App registration to an authorized HTTPS push and PR. Include private key provider examples, certificate provisioning, proxy-local secret rotation, the effect of changing installation permissions, separate CLI versions tested, and the precise unsupported commands. Make sure `make check` validates the example offline.
- [ ] Update the roadmap and handoff with commands, versions, outcomes and remaining blockers. Distinguish fixture success from live GitHub compatibility. Only with separate user approval, test against a dedicated disposable GitHub repository and least-privilege App. Never use the developer's personal token as a fallback. Until then label the feature experimental.

## 6. Review focus and references

Pay special attention to the following risks during review.

1. A name reused after a repository transfer must not silently redirect a running gateway to a different ID. Task C covers refresh and task D rejects redirects.
2. Token expiry during a large push must never cause an automatic second write. Tasks C and E cover it.
3. A valid operation name can conceal a different GraphQL document. Task F checks the document and every target.
4. An inherited login can make a broken proxy look successful. Tasks A and D require an isolated client with no alternate route.
5. Changes to shared CONNECT handling could weaken the existing cloud proxy. Tasks D and the regression suite protect it.

Use the [GitHub App JWT contract](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-json-web-token-jwt-for-a-github-app) and [installation token endpoint](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app) for signing, grant restrictions and expiry. Verify effective access using [installation repository listing](https://docs.github.com/en/rest/apps/installations#list-repositories-accessible-to-the-app-installation). See [installation authentication for HTTPS Git](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-as-a-github-app-installation), [Git smart HTTP](https://git-scm.com/docs/gitprotocol-http), [gh environment variables](https://cli.github.com/manual/gh_help_environment) and [gh REST and GraphQL support](https://cli.github.com/manual/gh_api).
