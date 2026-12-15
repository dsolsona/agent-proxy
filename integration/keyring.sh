#!/bin/bash
set -euo pipefail
if [[ -v DBUS_SESSION_BUS_ADDRESS || -v DBUS_STARTER_ADDRESS || -v DBUS_SESSION_BUS_PID || -v GNOME_KEYRING_CONTROL || -v GNOME_KEYRING_PID || -S ${XDG_RUNTIME_DIR:-/run/user/$UID}/bus ]]; then
    echo 'Refusing an existing user session' >&2
    exit 1
fi
umask 077
d=$(mktemp -d /tmp/ap-ring.XXXXXXXX)
trap 'rm -rf "$d"' EXIT
mkdir "$d"/{config,data,cache,run,state}
go build -o "$d/ap" ./cmd/ap
cat >"$d/config.yaml" <<'YAML'
version: 3
cloud:
  token: {env: FAKE}
mcp:
  servers:
    test: {address: 127.0.0.1:8101, tools: [test]}
YAML
go test -race -tags keyringfixture -c -o "$d/" ./internal/{gateway,database,cloud,githubapp}
cat >"$d/bus.conf" <<XML
<busconfig><type>session</type><listen>unix:path=$d/bus</listen>
<policy context="default"><allow own="*"/><allow send_destination="*"/><allow receive_sender="*"/></policy>
</busconfig>
XML
env -i HOME="$d" PATH=/usr/bin:/bin XDG_RUNTIME_DIR="$d/run" XDG_CONFIG_HOME="$d/config" \
 XDG_DATA_HOME="$d/data" XDG_CACHE_HOME="$d/cache" XDG_STATE_HOME="$d/state" \
 dbus-run-session --config-file="$d/bus.conf" -- bash -eu -c '
    cd "$HOME"
    printf synthetic | gnome-keyring-daemon --unlock --components=secrets >/dev/null
    ./ap init --keyring
    ./ap init --keyring
    test ! -e config/agent-proxy/operator/cloud.key
    test ! -e config/agent-proxy/operator/mcp.token
    ./ap start
    trap "./ap stop || true" EXIT
    ./ap status
    ./ap stop
    trap - EXIT
    ./gateway.test -test.run "^TestManagedKeyring$" -test.timeout 20s -test.v
    for pkg in database cloud githubapp gateway; do
        "./$pkg.test" -test.run "^TestDisposableKeyring$" -test.timeout 45s -test.v
    done
'
