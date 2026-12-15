#!/bin/bash
set -euo pipefail
d=$(mktemp -d)
name=ap-$$
trap 'if [[ -n ${pid:-} ]]; then kill "$pid" || true; fi; kind delete cluster --name "$name"; rm -rf "$d"' EXIT
export KUBECONFIG=$d/admin
kind create cluster --name "$name" --kubeconfig "$KUBECONFIG" --wait 90s
kubectl create serviceaccount reader
kubectl -n kube-system create role reader --verb=get,list,watch --resource=pods,pods/log,configmaps
kubectl -n kube-system create rolebinding reader --role=reader --serviceaccount=default:reader
kubectl -n kube-system create role stream --verb=get,create --resource=pods/exec
kubectl -n kube-system create rolebinding stream --role=stream --serviceaccount=default:reader
kubectl create token reader > "$d/token"
kubectl config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d > "$d/ca"
addr=$(kubectl config view -o jsonpath='{.clusters[0].cluster.server}')
sed -e "s|:3131|:$((20000+RANDOM))|" -e "s|127.0.0.1:6443|${addr#https://}|" -e "s|.local/cluster.pem|$d/ca|" -e "s|.local/service-account|$d/token|" examples/kube.yaml > "$d/config"
bin/agent-proxy kubeconfig -config "$d/config" > "$d/client"
bin/agent-proxy serve -config "$d/config" 2>"$d/log" &
pid=$!
sleep 0.2
kill -0 "$pid"
client(){ kubectl --kubeconfig "$d/client" --cache-dir "$d/cache" "$@"; }
client api-resources > "$d/resources"
grep -q pods "$d/resources"
client -n kube-system get pods
if client --as=admin --as-group=system:masters --token=caller get secrets 2>"$d/err"; then exit 1; fi
grep -q 'system:serviceaccount:default:reader' "$d/err"
timeout 20 kubectl --kubeconfig "$d/client" -n kube-system get configmaps --watch-only -o name >"$d/watch" &
watcher=$!
for n in {1..10}; do
 kubectl -n kube-system create configmap "fixture-$n"
 sleep 1
 if grep -q fixture "$d/watch"; then break; fi
done
kill "$watcher"
grep -q fixture "$d/watch"
client -n kube-system logs "kube-apiserver-$name-control-plane" --tail=5 > "$d/output"
test -s "$d/output"
client -n kube-system exec "etcd-$name-control-plane" -- etcd --version | grep "etcd Version"
if grep -Ff "$d/token" "$d/log"; then exit 1; fi
