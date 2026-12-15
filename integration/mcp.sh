#!/bin/bash
set -euo pipefail
d=$(mktemp -d)
trap 'if [[ -n ${pid:-} ]]; then kill "$pid" || true; fi; rm -rf "$d"' EXIT
docker build -q -t ap-mcp-test integration/mcp
openssl rand -hex 32 >"$d/token"
sed "s|.local/mcp-client|$d/token|" examples/mcp.yaml >"$d/config"
bin/agent-proxy serve -config "$d/config" 2>"$d/log" &
pid=$!
sleep .2
kill -0 "$pid"
docker run --rm --network host -e CLIENT_TOKEN="$(cat "$d/token")" ap-mcp-test
if grep -qFf "$d/token" "$d/log" || grep -q fixture "$d/log"; then exit 1; fi
