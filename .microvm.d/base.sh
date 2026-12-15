#!/usr/bin/env bash
# Executed by microvm-helper as dev inside a fresh Ubuntu amd64 seed.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

download() {
    curl --fail --silent --show-error --location --retry 4 --output "$work/$1" "$2"
    echo "$3  $work/$1" | sha256sum --check
}

download go.tar.gz https://go.dev/dl/go1.27.5.linux-amd64.tar.gz \
    174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
sudo tar -C /usr/local -xzf "$work/go.tar.gz"
sudo ln -sf /usr/local/go/bin/{go,gofmt} /usr/local/bin/

download kubectl https://dl.k8s.io/release/v1.37.4/bin/linux/amd64/kubectl \
    dbb78632a3ce9f64c5dbe98bf4200d3063ef67f806745cdf95caf0e1497f4ca8
download kind https://github.com/kubernetes-sigs/kind/releases/download/v0.33.0/kind-linux-amd64 \
    aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d
sudo install -m 0755 "$work/kubectl" "$work/kind" /usr/local/bin/

curl -fsSL --retry 4 https://packages.cloud.google.com/apt/doc/apt-key.gpg |
    gpg --batch --dearmor > "$work/cloud.gpg"
sudo install -m 0644 "$work/cloud.gpg" /usr/share/keyrings/cloud.gpg
echo 'deb [signed-by=/usr/share/keyrings/cloud.gpg] https://packages.cloud.google.com/apt cloud-sdk main' |
    sudo tee /etc/apt/sources.list.d/google-cloud-sdk.list >/dev/null
sudo apt-get -o Acquire::Retries=4 update
sudo env DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::Retries=4 install -y --no-install-recommends google-cloud-cli

go version
gcloud version
kubectl version --client
kind version
psql --version
docker version
