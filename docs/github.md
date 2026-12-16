# GitHub gateway (experimental)

A trusted host authenticates a local client and mediates Git smart HTTPS and
a small set of GitHub API requests. Choose a stored host gh login, a personal
access token or a GitHub App. Only the trusted daemon needs access to
upstream credentials. Keep its home directory and session separate from
the client. All three modes use local CONNECT authentication and TLS. Generate
a separate local password for each trust boundary.

In [version 2](README.md#resolve-host-secrets), move `listen` and `peer` under
`github` and convert `key` and `client_token` to secret mappings. Keep
`private_key` in its existing mapping format. Startup grant verification
gates every listener in the file. Refresh reads the App key again.

## Try the offline fixture first

Run `make test-github` on a Linux development worker with Go, Docker, OpenSSL,
tar, ldd, socat, Git and gh installed. The harness packages the installed
Ubuntu binaries and shared libraries locally. It expects /usr/bin/gh,
/usr/bin/git and /usr/lib/git-core. Run as a non-root Docker user.
The fixture uses a disposable self-signed server certificate from ap init,
a temporary bare repository, git http-backend and synthetic installation,
REST and GraphQL services. The client's only network interface is loopback.
Its only host mount contains ap, the public certificate, the local endpoint
and password, and a Unix socket. The test removes the container and its
scratch image on exit.

The matrix passed with Git 2.43.0 and gh 2.45.0 for an App, a synthetic
login in a temporary gh configuration and a token file. Both personal modes
also exercise default read-only denials, refusal of an account change and
recovery after restoring the pinned account. The write tests cover a clone with
60 additional branch tips, a large push, renewal, numeric pagination links
and operation-specific GraphQL responses. No live GitHub credentials were tested.
Other CLI versions, flags and GitHub schema changes may produce different
documents or permission requirements. A fixture success cannot establish
that GitHub still supports all fields requested by this gh version.

## Use a personal identity on the host

Copy [github-gh.yaml](../examples/github-gh.yaml) and replace the account
and repository names. For example, an operator signed in as example-user
can delegate reads with this policy.

```yaml
version: 3
github:
  auth: gh
  expected_account: example-user
  repositories: [demo/project]
```

The daemon runs `gh auth token --hostname github.com` with a ten-second
timeout and prompts disabled. Install gh in /usr/local/bin, /usr/bin or
/bin. Use the operator's stored login and an accessible, unlocked credential
store. The helper inherits trusted home, XDG, locale, GH_CONFIG_DIR and
session bus settings. It ignores proxy variables, GH_HOST, GH_TOKEN and
GITHUB_TOKEN. There is no fallback. Switch accounts on the host before
startup. Optional `expected_account` checks the login case-insensitively
for either personal method. It does not change the active login.
Keep the same operator home, XDG and gh settings at init and startup.
The checker treats the selected gh `hosts.yml` as a host secret. Init also
checks existing file aliases. Separate copies of a secret and changes to
paths or environment after initialization cannot be detected.

Alternatively use a fine-grained PAT limited to the required repositories
and operations. Replace just the auth line with the following mapping.

```yaml
  auth: {token: {keyring: {service: agent-proxy, account: work}}}
```

See [github-token.yaml](../examples/github-token.yaml) for PR creation.
All [host secret sources](README.md#resolve-host-secrets) work here.
Supply one nonempty printable ASCII token without spaces, optionally
ending in one LF. Keep the upstream token separate from `client_token`.
Never combine personal auth with app_id, installation_id or private_key.

List 1–500 repositories under one owner. Metadata reads are implicit.
Omitting permissions grants local read access to contents, issues and
pull_requests. An explicit nonempty map replaces all three defaults.
Use read or write for contents (Git) and pull_requests, and read for
issues. For example, `permissions: {contents: write}` permits fetch and
push but disables issue and PR routes.

GitHub REST issue lists and details can include PRs. Personal policies
therefore need both issues and pull_requests access for these routes.
With issues alone, the gateway allows the reviewed GraphQL issue list
and narrows the detail query to issues only. The stock client fixture
uses both permissions.
Personal PR detail queries omit status checks, workflow data and the
head repository object. Responses can still mention forks, users and
other resources linked from the selected repository. Review the
[operation limits](#limits) before granting write access.

```sh
bin/agent-proxy check -config config.yaml
bin/ap config show --effective -config config.yaml
bin/ap init -config config.yaml
bin/ap start
```

Only start contacts GitHub in this sequence. For foreground operation
after file-based init, run `bin/agent-proxy serve -config config.yaml`
instead of start. See [managed setup](README.md#manage-a-local-daemon-on-linux)
for client distribution. Skip the App and manual certificate steps below
when using generated material.

At startup and on the first authorized request after five minutes, the
daemon reads the selected source, verifies GET /user and checks GET
/repos/OWNER/REPO for every name. The numeric account ID and repository
numeric and node IDs must remain stable until restart. The gateway
accepts printable, non-space ASCII node IDs up to 1,024 bytes. A failed check blocks
access without reusing the old token. The shared refresh has 30 seconds
for one user lookup and a sequential request per repository. Large lists
can exceed this deadline or the upstream rate limit. Keep lists small. A 401
invalidates the cached token without replaying the request. Retry delays
are five seconds after rejection and 30 seconds after failed verification.
Replace file or provider secrets atomically. Restart for environment changes
or immediate revalidation. Revoke compromised tokens at GitHub.

**Visibility does not establish token scope or write access.** Public
metadata may be visible to a token without private access. A personal
login may have much broader privileges and writes act as that user.
GitHub can still deny locally allowed operations. Review repository
ownership before restart and stop the gateway during transfers or renames.
After local authorization, each personal Git, REST or GraphQL request
also checks the selected repository against its pins. Metadata reads check
the response itself. Other requests cost one additional GET with a
ten-second timeout, including each Git discovery and pack request. A failed
lookup prevents forwarding that operation. The check and the operation
are separate upstream requests, so a rename between them is still possible.

## Prepare a GitHub App on the host

1. Register a private GitHub App for one owner. Disable webhooks if unused.
   Grant only the required repository permissions. For the example, choose
   Contents and Pull requests read/write and Issues read. Install on selected
   repositories only. Record the App ID and the installation ID separately.
   Generate an RSA private key and store it on the host with mode 0600.
2. Copy [the example](../examples/github.yaml) to config.yaml. Replace IDs,
   repositories and paths. Use 1–500 explicit names from one owner. Names
   are case insensitive. Omit the .git suffix. The checker accepts read or
   write for contents, pull_requests and issues, and read for checks and
   actions. Those last two permissions do not enable additional routes.
3. Set exactly one private_key source. Use unencrypted PKCS#1 or PKCS#8
   PEM with an RSA key of at least 2048 bits. Each line below is an
   alternative under `github`.

```yaml
private_key: {file: .local/github-app.pem}
# private_key: {env: GITHUB_APP_PEM}
# private_key: {keyring: {service: agent-proxy, account: github}}
# private_key: {aws_secrets_manager: {secret_id: apps/github, region: us-east-1}}
# private_key: {gcp_secret_manager: {project: sample-project, secret: github, version: latest}}
```

The environment variable holds the PEM itself. For Linux Secret Service,
store a secret with matching service and account attributes. The host needs
secret-tool, AWS CLI v2 (SecretString) or gcloud (text secret) for the
respective adapter, in /usr/local/bin, /usr/bin or /bin. Provision a
noninteractive host identity with access only to that secret. Helpers have
a ten-second deadline and a 64 KiB decoded secret limit. Only fake helpers have
been tested. Restrict host configuration, executable directories and
provider credentials to trusted operators.

## Provision interception TLS and local authentication

On the host, create a dedicated server key, signing request and random local
password. Keep the server key separate from the GitHub App key.

```sh
umask 077
mkdir -p .local
openssl rand -hex 32 >.local/github-client
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
  -subj /CN=github.com -keyout .local/github-server.key -out .local/github.csr
```

Transfer only github.csr to an offline signer. In a private directory there,
create the dedicated CA once and sign the request using exactly two DNS SANs.

```sh
umask 077
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
  -days 365 -subj /CN=agent-github-ca -addext basicConstraints=critical,CA:TRUE \
  -keyout ca.key -out github-ca.pem
printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'extendedKeyUsage=serverAuth' \
  'subjectAltName=DNS:github.com,DNS:api.github.com' >server.ext
openssl x509 -req -in github.csr -CA github-ca.pem -CAkey ca.key \
  -CAcreateserial -days 30 -extfile server.ext -out github-server.pem
```

Return github-server.pem to the host under .local. Keep ca.key offline.
Transfer only github-ca.pem and the separate github-client password to
the assigned client over a trusted channel. Scope CA trust to these processes.
The CA permits interception of GitHub traffic. Never use it for a logged-in
personal client or add it to system trust.

```sh
bin/agent-proxy check -config config.yaml
# Run only on a provisioned host authorized for GitHub access
bin/agent-proxy serve -config config.yaml
```

`check` is offline. In App mode, before binding, `serve` loads TLS and local credentials,
signs an [App JWT](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-json-web-token-jwt-for-a-github-app),
requests a [narrow installation grant](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app)
and checks permissions and the complete [repository listing](https://docs.github.com/en/rest/apps/installations#list-repositories-accessible-to-the-app-installation).
Only implicit metadata read is allowed in addition to the configured grant.
Enterprise-wide access is unsupported. The process pins numeric and node
IDs through refresh. Verify names and ownership before each restart.

The gateway rereads the signing key on refresh and caches verified tokens
only in memory until five minutes before expiry. Concurrent requests share a
refresh with a 30-second deadline. Canceling one request ends its own wait
and leaves the refresh running for other clients. A failed refresh blocks
access for 30 seconds. A 401 invalidates the token with a five-second cooldown.
The gateway never retries a rejected push or PR creation. Check remote state
before repeating an interrupted write. After installation or permission
changes, update YAML, obtain any required owner approval and restart to
validate immediately. Revoke compromised keys and installations at GitHub.
Replace the local password on both ends and restart the gateway and clients
on rotation. Renew the leaf before expiry and restart to load it.

## Connect the client

Use a fresh agent environment without transferred GitHub login, host home,
SSH agent, Docker socket, cloud credentials or alternative network egress.
Use one dedicated loopback listener and local password per trust boundary.
Anyone who obtains that password can use the policy. The password is present
in child proxy environment variables and crosses loopback as Basic auth.
Protect the local port, environment and process account even during restarts.

For the isolated Linux deployment exercised by the fixture, expose a Unix
socket in a private relay directory on the gateway host. With socat, an
operator can run the following on the host, mounting only the relay
directory read-only at /relay in the network-disabled client container.
Use matching unprivileged UIDs and protect the directory with mode 0700.

```sh
socat UNIX-LISTEN:/private/relay/socket,mode=0600,fork TCP4:127.0.0.1:3134
```

Start the client-side relay inside the container in a separate process.

```sh
socat TCP4-LISTEN:3134,bind=127.0.0.1,reuseaddr,fork UNIX-CONNECT:/relay/socket
```

The test uses a Go host relay with the same socket path arrangement.
For a remote VM use a protected operator-managed encrypted forward with
loopback endpoints. Never bind the plaintext proxy to a shared network.
A client with independent egress or a generic CONNECT proxy can bypass
this policy for public content. Launchers are conveniences. The gateway
checks every request regardless of client flags.

Install ap alongside the real binaries. Set absolute paths in the agent
shell. AP_CLOUD_PASSWORD is the existing local proxy password file setting.
Give GitHub its own password distinct from any gcloud listener.

```sh
export AP_CA=/client/github-ca.pem AP_CLOUD_PASSWORD=/client/github-client
export AP_CONFIG="$(mktemp -d)" AP_PROXY=http://127.0.0.1:3134
git() { /opt/agent/bin/ap git "$@"; }
gh() { /opt/agent/bin/ap gh "$@"; }
git clone https://github.com/OWNER/REPO.git
cd REPO
git config user.name 'Coding agent'
git config user.email 'agent@example.invalid'
git switch -c codex/example
# Edit files, then stage and commit the intended changes
git push -u origin HEAD
gh api repos/OWNER/REPO
gh api --paginate 'repos/OWNER/REPO/issues?per_page=10'
gh issue list -R OWNER/REPO
gh issue view 1 -R OWNER/REPO
gh pr create -R OWNER/REPO --head codex/example --base main --title Example --body 'Test change'
gh pr list -R OWNER/REPO
gh pr view 1 -R OWNER/REPO
```

Replace OWNER/REPO and issue or PR numbers. Use only authorized repositories
for writes. The functions preserve arguments and ap execs binaries via PATH.
Direct `ap git` and `ap gh` work identically. Use a clean private AP_CONFIG
directory for each session and remove it afterwards. Git uses repository-local
identity settings, ignores global and system config, disables credential
helpers and prompts, and accepts HTTPS only. To rewrite an existing SSH-style
remote locally, use
`git config --local url.https://github.com/.insteadOf git@github.com:`.
No SSH fallback is available. gh gets a placeholder token and passes Git
settings to its children. Do not log child environments or enable tracing.

## Limits

- CONNECT to github.com or api.github.com on 443 only. Each tunnel carries
  one HTTP/1.1 request. Redirects, upgrades and ambiguous paths fail closed.
  Git upload-pack and receive-pack stream with a one-hour request deadline.
  Git can gzip upload-pack negotiation during clones and fetches. The gateway
  forwards these bytes unchanged. Other request encodings are rejected.
  Every HTTPS submodule needs its own repository grant.
- REST supports repository metadata, issue and pull lists and numeric details,
  page and per_page, and same-repository PR creation. Numeric pagination
  links must match the pinned repository ID and the requested collection.
  The gateway rewrites them to the authorized owner/repository path.
  Use branch names for head and base. HEAD, full refs and fork selectors
  are rejected. API requests use a fixed JSON Accept header. PR patch and
  diff formats are unsupported. JSON requests are limited to 1 MiB and API
  results to 16 MiB.
- GraphQL accepts the exact reviewed gh documents for the commands above,
  including open lists and pagination. The gateway omits retired Projects
  classic cards from detail queries and fork parent data from the repository
  lookup. Use explicit repository, head and base. No fork selector, generic
  GraphQL, viewer, search, organization, workflow administration,
  merge endpoint, browser login, LFS, packages or release assets.
- GitHub controls upstream permissions and repository rules. Contents write can
  enable force pushes and pushes to any branch that GitHub allows. The
  gateway provides no branch ownership, branch read isolation or guarantee
  against merging. Configure rulesets, keep the delegated identity off bypass lists and
  review CI triggers and workflow secret exposure before enabling writes.
