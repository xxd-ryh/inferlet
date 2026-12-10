# Install

Three paths, in increasing fidelity. All are namespaced-safe (no cluster-admin required beyond CRD install).

## 0. Prereqs

| Tool | Version | Notes |
|---|---|---|
| kubectl | 1.28+ | matches cluster |
| helm | 3.12+ | chart install |
| kind | 0.22+ | demo only |
| GPU nodes | optional | demo runs zero-GPU mock engine |

## 1. Demo (laptop, 5 min)

```bash
git clone https://github.com/xxd-ryh/inferlet && cd inferlet
make demo
```

What it does: kind cluster → builds 3 images → loads into kind → applies CRD + RBAC → helm install (operator + gateway + demo engine) → applies a demo `InferenceService` → port-forwards and smoke-tests. Idempotent; `make demo-clean` tears down.

## 2. Helm (existing cluster)

```bash
helm repo add inferlet https://charts.inferlet.io   # or use charts/ in this repo
helm install inferlet charts/inferlet \
  --namespace inferlet-system --create-namespace \
  --set demo.enabled=false \
  --set gateway.backends="inferlet-engine-a.inferlet.svc:8000,inferlet-engine-b.inferlet.svc:8000"
```

Then declare each model:

```bash
kubectl apply -f config/samples/inferenceservice-demo.yaml
kubectl get inferenceservices
```

## 3. Plain manifests (agent-readable)

For automation / GitOps / Claude-style agents installing into a cluster without helm:

```bash
# 1. CRD
kubectl apply -f config/crd/inferenceservice.yaml

# 2. RBAC (operator service account, least privilege — secrets are read-only)
kubectl apply -f config/rbac/rbac.yaml

# 3. Operator + gateway (use charts/inferlet/templates/*.yaml as reference manifests)

# 4. Declare models
kubectl apply -f config/samples/inferenceservice-demo.yaml
```

Verification:

```bash
kubectl -n inferlet-system get deploy inferlet-operator
kubectl -n <model-ns> get isvc <name> -o jsonpath='{.status.endpoint}'
curl <endpoint>/v1/models
```

## Model auth

HF-gated or private models: create a Secret with `HF_TOKEN`, reference it via `spec.model.authSecret`. The operator mounts it as `envFrom` only — secret contents never appear in events, logs, or status.

## Upgrades & rollback

Helm-managed: `helm upgrade` / `helm rollback inferlet`. CRD versions are additive per our compatibility policy (see docs/COMPATIBILITY.md) — no breaking schema drops within a minor release.
