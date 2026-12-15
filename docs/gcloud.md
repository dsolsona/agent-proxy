# Google Cloud with gcloud

[Operator guide](README.md) · [Complete example](../examples/cloud.yaml)

Use `ap gcloud` for read requests to Compute, Storage, Cloud Resource Manager
and Service Networking. The proxy terminates TLS on this dedicated listener,
then verifies upstream TLS and adds the host's access token. The ordinary
HTTP listener cannot inject credentials.

For a [combined gateway](README.md#resolve-host-secrets), put `listen` and
`peer` under `cloud`. Convert `key`, `password` and `token` to source mappings.
Keep `cert` as a path. Start the combined file once and keep the same
`AP_PROXY` and client file settings. The cloud password must be unique.

## Prepare the gateway

For a disposable test with stock gcloud and fake APIs, run `make test-cloud`.
For a real deployment use a dedicated identity. Its grants determine what a
client can read across **all four APIs**. A project flag is not a policy.

1. Copy the example to `.local/cloud.yaml`. Create the private directory
   with `install -d -m 700 .local`. Keep paths relative to the repo root.
2. Provide `.local/cloud.pem` and `.local/cloud.key`. The server certificate
   must cover all four DNS names below. Give clients its issuer's public CA.
3. Put a current access token in `.local/token` and replace it atomically
   before expiry. Alternatively replace `token` with `refresh: /absolute/helper`.
   That executable runs per request with only `PATH=/usr/bin:/bin`, has ten
   seconds to return and must print only the token to stdout.
4. Create a separate 32-byte hex-encoded client password and start the gateway.

```sh
(umask 077 && openssl rand -hex 32 > .local/cloud-client)
bin/agent-proxy check -config .local/cloud.yaml
bin/agent-proxy serve -config .local/cloud.yaml
```

### Disposable certificate example

Run once **before starting** if you need test certificates. Use an empty
private directory for these files. Keep both private keys on the trusted side.

```sh
umask 077
openssl req -x509 -newkey rsa:2048 -nodes -days 7 -subj /CN=local-cloud-ca \
  -addext basicConstraints=critical,CA:TRUE \
  -keyout .local/ca.key -out .local/ca.pem
openssl req -new -newkey rsa:2048 -nodes -subj /CN=compute.googleapis.com \
  -keyout .local/cloud.key -out .local/cloud.csr
openssl x509 -req -days 7 -in .local/cloud.csr -CA .local/ca.pem \
  -CAkey .local/ca.key -CAcreateserial -out .local/cloud.pem -extfile /dev/stdin <<'EOF'
subjectAltName=DNS:compute.googleapis.com,DNS:storage.googleapis.com,DNS:cloudresourcemanager.googleapis.com,DNS:servicenetworking.googleapis.com
extendedKeyUsage=serverAuth
EOF
```

## Connect the client

Give the client only the local password file and public CA. Place them in a
private client directory. Set `PROJECT_ID` to an authorized project first.

```sh
export AP_CLOUD_PASSWORD="$PWD/cloud-client" AP_CA="$PWD/ca.pem"
export AP_PROXY=http://127.0.0.1:3130
export AP_CONFIG="$(mktemp -d)"
ap gcloud compute instances list --project="${PROJECT_ID:?set PROJECT_ID}" --format=json
```

Expect a JSON list. `ap` needs the installed gcloud executable on PATH.
It disables SDK credential loading and scopes CA trust to the child.
Do not install this CA system-wide. The local password travels in the
child environment and via Basic auth over loopback. Restart after password
or certificate rotation.

Only HTTP/1.1 GET and HEAD with one request per tunnel are supported.
Uploads, redirects, gRPC and gsutil are outside the preview. If a request
fails, check the four names, local password, CA, token expiry and IAM grants.
