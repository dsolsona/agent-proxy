#!/bin/bash
set -euo pipefail
d=$(mktemp -d)
name=ap-$(openssl rand -hex 6)
cleanup() {
  if [[ -n ${managed:-} ]]; then bin/ap stop || true; fi
  if [[ -n ${watcher:-} ]]; then kill "$watcher" || true; wait "$watcher" || true; fi
  if [[ -n ${pid:-} ]]; then kill "$pid" || true; wait "$pid" || true; fi
  local status=0
  kind delete cluster --name "$name" || status=$?
  rm -rf "$d"
  return "$status"
}
trap cleanup EXIT
export HOME=$d XDG_CACHE_HOME=$d/cache KUBECONFIG=$d/admin
umask 077
for identity in staging other; do
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj "/CN=$identity" -addext basicConstraints=CA:FALSE -addext extendedKeyUsage=clientAuth -keyout "$d/$identity.key" -out "$d/$identity.pem"
done
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj /CN=gateway -addext subjectAltName=IP:127.0.0.1 -addext extendedKeyUsage=serverAuth -keyout "$d/gateway.key" -out "$d/staging-gateway.pem"
kind create cluster --name "$name" --kubeconfig "$KUBECONFIG" --wait 90s
kubectl create serviceaccount reader
kubectl -n kube-system create role reader --verb=get,list,watch --resource=pods,pods/log,configmaps
kubectl -n kube-system create rolebinding reader --role=reader --serviceaccount=default:reader
kubectl -n kube-system create role stream --verb=get,create --resource=pods/exec
kubectl -n kube-system create rolebinding stream --role=stream --serviceaccount=default:reader
kubectl create token reader > "$d/token"
kubectl config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d > "$d/ca"
addr=$(kubectl config view -o jsonpath='{.clusters[0].cluster.server}')
port=$((20000+RANDOM))
sed -e "s|:3131|:$port|" -e "s|.local/gateway.pem|$d/staging-gateway.pem|" -e "s|.local/gateway.key|$d/gateway.key|" -e "s|.local/staging.pem|$d/staging.pem|" -e "s|127.0.0.1:6443|${addr#https://}|" -e "s|.local/cluster.pem|$d/ca|" -e "s|.local/service-account|$d/token|" examples/kube.yaml > "$d/config"
bin/agent-proxy kubeconfig -config "$d/config" > "$d/client"
bin/agent-proxy serve -config "$d/config" 2>"$d/log" &
pid=$!
sleep 0.2
kill -0 "$pid"
probe(){ curl -qsS --noproxy '*' --max-time 5 --cacert "$d/staging-gateway.pem" "$@" "https://127.0.0.1:$port/version" >/dev/null; }
if probe 2>"$d/anonymous" || probe --cert "$d/other.pem" --key "$d/other.key" 2>"$d/other"; then exit 1; fi
probe --fail --cert "$d/staging.pem" --key "$d/staging.key"
client(){ kubectl --kubeconfig "$d/client" --cache-dir "$d/cache" "$@"; }
export XDG_CONFIG_HOME="$d/xdg"
bin/ap init -config "$d/config" --client-key "$d/staging.key"
bin/ap kubectl staging get pods -n kube-system
if bin/ap kubectl staging get secrets 2>"$d/denied"; then exit 1; fi
grep -q 'system:serviceaccount:default:reader' "$d/denied"
client api-resources > "$d/resources"
grep -q pods "$d/resources"
client -n kube-system get pods
if client --as=admin --as-group=system:masters --token=caller get secrets 2>"$d/err"; then exit 1; fi
grep -q 'system:serviceaccount:default:reader' "$d/err"
timeout 20 kubectl --cache-dir "$d/cache" --kubeconfig "$d/client" -n kube-system get configmaps --watch-only -o name >"$d/watch" &
watcher=$!
for n in {1..10}; do
 kubectl -n kube-system create configmap "fixture-$n"
 sleep 1
 if grep -q fixture "$d/watch"; then break; fi
done
kill "$watcher"
wait "$watcher" || true
unset watcher
grep -q fixture "$d/watch"
client -n kube-system logs "kube-apiserver-$name-control-plane" --tail=5 > "$d/output"
test -s "$d/output"
client -n kube-system exec "etcd-$name-control-plane" -- etcd --version | grep "etcd Version"
if grep -Ff "$d/token" "$d/log"; then exit 1; fi

# Exercise a fresh managed v3 setup against the same disposable RBAC grant.
kill "$pid"
wait "$pid"
unset pid
export XDG_CONFIG_HOME="$d/managed"
cat >"$d/v3" <<YAML
version: 3
kube:
  listen: 127.0.0.1:$port
  context: staging
  server: ${addr#https://}
  ca: $d/ca
  token: {file: $d/token}
YAML
bin/ap init -config "$d/v3"
bin/ap start
managed=yes
bin/ap kubectl staging get pods -n kube-system
if bin/ap kubectl staging get secrets 2>"$d/denied"; then exit 1; fi
grep -q 'system:serviceaccount:default:reader' "$d/denied"
bin/ap stop
unset managed
