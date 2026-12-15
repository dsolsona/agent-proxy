#!/bin/bash
set -euo pipefail
if [[ -v DBUS_SESSION_BUS_ADDRESS || -v GNOME_KEYRING_CONTROL || -v GNOME_KEYRING_PID || -S ${XDG_RUNTIME_DIR:-/run/user/$UID}/bus ]]; then
    echo 'Refusing an existing user session' >&2
    exit 1
fi
umask 077
d=$(mktemp -d /tmp/ap-ring.XXXXXXXX)
trap 'rm -rf "$d"' EXIT
mkdir "$d"/{config,data,cache,run,state}
go test -race -tags keyringfixture -c -o "$d/test" ./internal/gateway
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
    ./test -test.run "^TestDisposableKeyring$" -test.timeout 45s -test.v
'
