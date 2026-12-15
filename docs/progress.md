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

Next run kubectl --kubeconfig /tmp/ap-kind get nodes and test scoped RBAC.
