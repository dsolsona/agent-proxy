# Kubernetes with kubectl

[Operator guide](README.md) · [Complete example](../examples/kube.yaml)

Each daemon supports one Kubernetes context. The client proves its identity with a local
certificate. The gateway pins that certificate and uses a separate service
account to talk to Kubernetes. Cluster RBAC controls allowed operations.

For a disposable demonstration use `make test-kube`. The steps below assume
you already have an authorized cluster, a dedicated service account and its
CA. Start with a private directory and fresh keys. These example pairs expire
after seven days.

In a [combined file](README.md#resolve-host-secrets), move `listen` and `peer`
under `kube`. Use sources for `key` and `token`. Keep `client`, `cert` and `ca`
as paths. On the trusted side run `bin/agent-proxy kubeconfig -config config.yaml`.
It selects the one kube endpoint offline and emits only client-side paths.
Distribute that output with the public gateway certificate.

## On the gateway

```sh
umask 077
mkdir -p .local
cp -n examples/kube.yaml .local/kube.yaml
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 7 \
  -subj /CN=gateway -addext subjectAltName=IP:127.0.0.1 -addext extendedKeyUsage=serverAuth \
  -keyout .local/gateway.key -out .local/gateway.pem
```

Edit `.local/kube.yaml`. Set `server` to the API server's IPv4 address and
port, without a URL scheme. Its certificate must cover that IP. Provide the
cluster CA at `.local/cluster.pem` and the rotating service account token at
`.local/service-account`. The proxy rereads the token for each request.
The local certificate above serves only the client-facing listener.

## On the client

In a private directory where you will keep the kubeconfig, run

```sh
umask 077
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 7 \
  -subj /CN=staging -addext basicConstraints=CA:FALSE -addext extendedKeyUsage=clientAuth \
  -keyout staging.key -out staging.pem
```

Exchange only the public certificates over a trusted channel. For the
`staging` context, place the client's `staging.pem` at `.local/staging.pem`
on the gateway. Give the client `.local/gateway.pem` as `staging-gateway.pem`.
For another context, replace `staging` in the client filenames and update
the host's `client` path. Each private key stays where it was generated.

## Start and verify

On the gateway run

```sh
bin/agent-proxy check -config .local/kube.yaml
bin/agent-proxy kubeconfig -config .local/kube.yaml > .local/client.yaml
bin/agent-proxy serve -config .local/kube.yaml
```

Copy `client.yaml` beside the client's three files. It contains relative
paths. From that client directory run

```sh
kubectl --kubeconfig client.yaml config current-context
kubectl --kubeconfig client.yaml api-resources
```

Expect `staging` and the resources visible to the service account. For TLS
errors verify the pinned client leaf, filename prefixes and certificate dates.
Renew both pairs before expiry, exchange the new public certificates and
restart. The gateway rebuilds headers, verifies cluster TLS and rejects
redirects. Watches, logs and v5 WebSocket exec are supported when authorized.
Legacy SPDY and port forwarding are outside this preview.
