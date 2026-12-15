# Development handoff

Baseline 522c14a on codex/agent-proxy was clean. Prior HTTP/HTTPS curl smoke
passed on the laptop (009abf3). Worker baseline make check, docker info
(29.10.2), go version (1.27.5), isolated gcloud version (595.0.0), kubectl
version --client (1.37.4), kind version (0.33.0), psql --version (16.16)
and pinned Go guidelines ran. Docker pulled postgres:16 and kind created
ap-test with a Ready node. No laptop integration required.

## Cloud

make check, git diff --check and make test-cloud passed. Stock Compute instances
list, Storage buckets list and services vpc-peerings list --network=test parsed
local fixtures via one listener. Observed compute, storage, cloudresourcemanager
and servicenetworking under googleapis.com. Race tests cover 2 MiB response,
host helper rotation/failure, synthetic bearer replacement, redaction, service,
SNI, authority, query credentials and redirect denials. No live IAM, real token
refresh or public upstream tested. See README for transport and isolation limits.

## Kubernetes

kubectl --kubeconfig /tmp/ap-kind get nodes showed Ready. Removed ap-test.
make test-kube passed on a fresh Docker kind v1.37.0 cluster with discovery,
pod list, watch events, API logs, WebSocket etcd --version exec and forbidden
secret reads under the configured service account despite caller impersonation.
An overlapping trial collided on 3131 and CoreDNS readiness delayed cleanup.
The script now varies the port, checks the process and uses an already running
static pod. make check and git diff --check passed. No external cluster tested.

## PostgreSQL

make check, git diff --check and make test-postgres passed. Stock psql 16
against Docker postgres:16 returned reader|t from current_user and pg_stat_ssl.
Missing then restored secret, bad CA, local password, unassigned resource,
invalid control token, startup options, role mismatch and SET ROLE denials
were exercised. Disconnect cut a sleeping psql session. SIGTERM closed the
reopened port. Race tests check concurrent idempotence, fixed and dynamic
allocation, ambiguous disconnect, expiry after socket close and always-on.
pgx handles negotiation and authentication. Local secrets require trusted
loopback. No query cancellation or live secret provider verified.

Next test namespaced MCP tools/list and tools/call against local servers.
