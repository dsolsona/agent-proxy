#!/bin/bash
set -euo pipefail
image=$(bash integration/github/clients.sh)
name=ap-github-$$
cleanup() {
    docker rm -f "$name" >/dev/null 2>&1 || true
    docker image rm "$image" >/dev/null
}
trap cleanup EXIT
trap 'exit 1' INT TERM
AP_TEST_IMAGE=$image AP_TEST_CONTAINER=$name go test -race -timeout 120s -count=1 -v ./internal/githubapp -run TestClients
