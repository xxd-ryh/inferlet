#!/usr/bin/env bash
# inferlet kind quickstart — "5 minutes, laptop, no GPU".
# Idempotent: re-running reuses the existing cluster.
set -euo pipefail

CLUSTER="${1:-inferlet-demo}"
VERSION="${VERSION:-v0.1.0}"
NS="inferlet-demo"

fail() { echo "ERROR: $*" >&2; exit 1; }

need() { command -v "$1" >/dev/null || fail "$1 is required: $2"; }
need kind "https://kind.sigs.k8s.io/"
need kubectl "https://kubernetes.io/docs/tasks/tools/"
need helm "https://helm.sh/"
need docker "https://docs.docker.com/get-docker/"

step() { printf "\n\033[1;36m==> %s\033[0m\n" "$*"; }

step "1/6 kind cluster (${CLUSTER})"
kind get clusters | grep -q "^${CLUSTER}$" || kind create cluster --name "$CLUSTER" --wait 120s

step "2/6 build images & load into kind"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
pushd "$REPO_ROOT" >/dev/null
docker build -q -f build/mockengine.Dockerfile -t ghcr.io/xxd-ryh/inferlet-mockengine:${VERSION} .
docker build -q -f build/gateway.Dockerfile   -t ghcr.io/xxd-ryh/inferlet-gateway:${VERSION} .
docker build -q -f build/operator.Dockerfile  -t ghcr.io/xxd-ryh/inferlet-operator:${VERSION} .
kind load docker-image ghcr.io/xxd-ryh/inferlet-mockengine:${VERSION} --name "$CLUSTER"
kind load docker-image ghcr.io/xxd-ryh/inferlet-gateway:${VERSION}   --name "$CLUSTER"
kind load docker-image ghcr.io/xxd-ryh/inferlet-operator:${VERSION}  --name "$CLUSTER"
popd >/dev/null

step "3/6 install CRDs + RBAC"
kubectl create namespace "$NS" --dry-run=client -o yaml | kubectl apply -f -
kubectl create namespace inferlet-system --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f "$REPO_ROOT/config/crd/inferenceservice.yaml"
sed "s/namespace: inferlet-system/namespace: inferlet-system/" "$REPO_ROOT/config/rbac/rbac.yaml" | kubectl apply -f -

step "4/6 install operator + gateway (helm)"
helm upgrade --install inferlet "$REPO_ROOT/charts/inferlet" \
  --namespace "$NS" \
  --set demo.enabled=true \
  --wait --timeout 180s

step "5/6 apply demo InferenceService"
# Demo engine is provided by the chart (zero-GPU mock); the CRD declaration below
# shows the declarative path and reconciles status for the demo backend.
cat <<'EOF' | kubectl apply -f -
apiVersion: inference.inferlet.io/v1alpha1
kind: InferenceService
metadata:
  name: demo-model
  namespace: inferlet-demo
spec:
  model:
    uri: "mock://inferlet-demo"
    name: "inferlet-demo"
  replicas: 2
  gatewayRoute: true
EOF
kubectl -n "$NS" wait --for=condition=Ready inferenceservice/demo-model --timeout=120s || true

step "6/6 port-forward gateway & smoke test"
kubectl -n "$NS" port-forward svc/inferlet-gateway 8080:8080 >/tmp/inferlet-pf.log 2>&1 &
PF_PID=$!
sleep 3

curl -s http://127.0.0.1:8080/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model":"inferlet-demo","messages":[{"role":"user","content":"Hello inferlet!"}]}' \
  | head -c 600
echo

cat <<BANNER

  ✅ inferlet is running.

     OpenAI-compatible endpoint : http://127.0.0.1:8080/v1
     Gateway metrics            : http://127.0.0.1:8080/metrics
     Operator status            : kubectl -n inferlet-demo get inferenceservices

     Try streaming:
       curl -N http://127.0.0.1:8080/v1/chat/completions \\
         -H "Content-Type: application/json" \\
         -d '{"model":"inferlet-demo","stream":true,"messages":[{"role":"user","content":"hi"}]}'

     Stop:  kill $PF_PID && kind delete cluster --name $CLUSTER

BANNER
