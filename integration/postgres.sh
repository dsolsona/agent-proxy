#!/bin/bash
set -euo pipefail
d=$(mktemp -d)
name=ap-pg-$$
cleanup() {
  if [[ -n ${managed:-} ]]; then managed_ap stop || true; fi
  if [[ -n ${pid:-} ]]; then kill "$pid" || true; wait "$pid" || true; fi
  if [[ -n ${cid:-} ]]; then docker rm -fv "$cid" >/dev/null || echo "fixture cleanup failed" >&2; fi
  rm -rf "$d"
}
trap cleanup EXIT
for file in control client-password upstream; do openssl rand -hex 32 >"$d/$file"; done
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj /CN=test -addext subjectAltName=IP:127.0.0.1 -keyout "$d/server.key" -out "$d/postgres.pem"
cid=$(docker run --rm --tmpfs /var/lib/postgresql/data -d --name "$name" -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$(openssl rand -hex 32)" -e POSTGRES_DB=app -v "$d/server.key:/server.key:ro" -v "$d/postgres.pem:/server.pem:ro" --entrypoint bash postgres:16 -c '
install -m 600 -o postgres /server.key /tmp/server.key
exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/server.pem -c ssl_key_file=/tmp/server.key')
for i in {1..60}; do
 if docker exec "$name" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
 sleep 1
done
docker exec -i "$name" psql -X -v ON_ERROR_STOP=1 -U postgres -d app <<SQL
CREATE ROLE reader LOGIN PASSWORD '$(cat "$d/upstream")';
SQL
addr=$(docker port "$name" 5432/tcp)
export AP_CONTROL=127.0.0.1:$((20000+RANDOM)) AP_TOKEN=$d/control
sed -e "s|127.0.0.1:5432|$addr|" -e "s|127.0.0.1:3132|$AP_CONTROL|" -e "s|.local/|$d/|g" examples/postgres.yaml >"$d/config"
sed -n '/^    staging:/,$p' "$d/config" | sed 's/staging:/reporting:/; s/secret: .*/env: DB_PASSWORD/' >"$d/reporting"
cat "$d/reporting" >>"$d/config"
mv "$d/upstream" "$d/later"
DB_PASSWORD="$(cat "$d/later")" bin/agent-proxy serve -config "$d/config" 2>"$d/log" &
pid=$!
sleep .3
kill -0 "$pid"
(
  export XDG_CONFIG_HOME="$d/xdg"
  unset AP_CONTROL AP_TOKEN
  bin/ap init -config "$d/config"
  if bin/ap psql staging -Atc 'select 1' >"$d/err" 2>&1; then exit 1; fi
  for i in {1..30}; do [[ -z $(bin/ap connections) ]] && break; sleep .1; done
  [[ -z $(bin/ap connections) ]]
)
port=$(bin/ap connect staging)
[[ $(bin/ap connect staging) == "$port" ]]
bin/ap connections | grep -Fx "staging 127.0.0.1:$port"
if bin/ap connect denied || AP_TOKEN=$d/client-password bin/ap connections; then exit 1; fi
export PGPASSWORD=$(cat "$d/client-password") PGHOST=127.0.0.1 PGPORT=$port PGUSER=reader PGDATABASE=app PGSSLMODE=disable PGCONNECT_TIMEOUT=3
query(){ psql -XAtw -v ON_ERROR_STOP=1 -c "$1"; }
deny(){ if "$@" >"$d/err" 2>&1; then exit 1; fi; }
deny query 'select 1'
mv "$d/later" "$d/upstream"
(
  export XDG_CONFIG_HOME="$d/xdg"
  unset AP_CONTROL AP_TOKEN
  bin/ap psql staging -Atc 'select current_user' | grep -Fx reader
  bin/ap connections | grep -Fx "staging 127.0.0.1:$port"
)
deny env PGPASSWORD=wrong psql -Xw -c 'select 1'
deny env PGUSER=postgres psql -Xw -c 'select 1'
deny env PGOPTIONS=-crole=postgres psql -Xw -c 'select 1'
deny env PGCLIENTENCODING=SQL_ASCII psql -Xw -c 'select 1'
query 'select current_user,ssl from pg_stat_ssl where pid=pg_backend_pid()' | grep -Fx 'reader|t'
PGCLIENTENCODING=LATIN1 PGAPPNAME=integration query "select current_setting('client_encoding'),current_setting('application_name')" | grep -Fx 'LATIN1|integration'
deny query 'set role postgres'
mv "$d/postgres.pem" "$d/right"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj /CN=wrong -keyout "$d/wrong.key" -out "$d/postgres.pem"
deny query 'select 1'
mv "$d/right" "$d/postgres.pem"
query 'select pg_sleep(30)' >"$d/result" 2>&1 &
session=$!
sleep .5
kill -0 "$session"
bin/ap disconnect
if wait "$session"; then exit 1; fi
[[ -z $(bin/ap connections) ]]
deny query 'select 1'
other=$(bin/ap connect reporting)
[[ $other != "$port" ]]
deny query 'select 1'
PGPORT=$other query 'select 1' | grep -Fx 1
bin/ap disconnect reporting
[[ $(bin/ap connect staging) == "$port" ]]
kill "$pid";wait "$pid";unset pid
deny query 'select 1'
for file in control client-password upstream; do if grep -qFf "$d/$file" "$d/log"; then exit 1; fi; done

# The operator receives no libpq variables or personal client configuration.
managed_ap(){ env -i PATH="$PATH" HOME="$d" XDG_CONFIG_HOME="$d/managed" bin/ap "$@"; }
# Role creation used command substitution. Match those bytes exactly in v3.
tr -d '\n' <"$d/upstream" >"$d/exact"
cat >"$d/v3" <<YAML
version: 3
postgres:
  listen: $AP_CONTROL
  connections:
    staging:
      host: ${addr%:*}
      port: ${addr##*:}
      database: app
      user: reader
      password: {file: $d/exact}
      ca: $d/postgres.pem
YAML
managed_ap init -config "$d/v3"
managed_ap start
managed=yes
managed_ap psql staging -Atc 'select current_user,ssl from pg_stat_ssl where pid=pg_backend_pid()' | grep -Fx 'reader|t'
for i in {1..30}; do [[ -z $(managed_ap connections) ]] && break; sleep .1; done
[[ -z $(managed_ap connections) ]]
managed_ap stop
unset managed
