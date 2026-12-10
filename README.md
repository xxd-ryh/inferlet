<div align="center">

# inferlet

**Declarative LLM serving on Kubernetes — one YAML, one OpenAI-compatible endpoint, prefix-cache-aware routing included.**

*Like deploying a normal service, but the service is a 70B model.*

[![CI](https://github.com/xxd-ryh/inferlet/actions/workflows/ci.yml/badge.svg)](https://github.com/xxd-ryh/inferlet/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.22-00ADD8?logo=go)](https://go.dev)
[![K8s](https://img.shields.io/badge/K8s-1.28%2B-326CE5?logo=kubernetes)](docs/COMPATIBILITY.md)

[Quickstart](#quickstart-5-minutes-laptop-no-gpu) · [Why](#why) · [Architecture](#architecture) · [Benchmarks](docs/BENCHMARKS.md) · [Roadmap](#roadmap)

</div>

---

## Quickstart (5 minutes, laptop, no GPU)

The demo runs a **zero-GPU mock engine** so you can validate the whole stack — CRD → operator → gateway → metrics — before touching any weights. Swap in vLLM + a real model by changing one field.

```bash
git clone https://github.com/xxd-ryh/inferlet
cd inferlet && make demo   # kind + helm + smoke test, ~5 min
```

Then:

```bash
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model":"inferlet-demo","messages":[{"role":"user","content":"Hello inferlet!"}]}'
```

**One YAML, one endpoint:**

```yaml
apiVersion: inference.inferlet.io/v1alpha1
kind: InferenceService
metadata:
  name: qwen2.5-32b
spec:
  model:
    uri: "Qwen/Qwen2.5-32B-Instruct"
    name: "qwen2.5-32b"
    authSecret: "hf-token"
  replicas: 3
  autoscaling:
    minReplicas: 3
    maxReplicas: 12
    targetQueueDepth: 8        # scale on queue depth, not GPU utilization
  engine:
    type: vllm                 # or sglang
    args: ["--enable-prefix-caching"]
  tensorParallel: 2
  gatewayRoute: true
```

## Why

You **can** run vLLM on K8s yourself. What you get for free with inferlet instead:

| Without inferlet, you build... | inferlet gives you |
|---|---|
| Hand-rolled Deployment/Service/HPA glue per model | One `InferenceService` CRD per model, reconciled & self-healing |
| Round-robin routing that **destroys** engine prefix caching | Prefix-affinity routing: same prompt prefix → same replica → KV cache actually hits |
| HPA on GPU utilization (lags badly for bursty LLM traffic) | SLO-driven autoscaling on queue depth / latency |
| Zero visibility until something breaks | Grafana dashboard on day one: P95 client-perceived latency, tokens/s, cache hit ratio, queue depth |

**Positioning:** inferlet is the *scheduling & orchestration layer*. It does **not** replace vLLM/SGLang — it wraps them. We deliberately stay out of the engine business.

**Differentiation in one line:** llm-d-class capability, kind-class onboarding. If you need PD disaggregation, hierarchical KV offloading, and multi-accelerator fleets at production scale today, [llm-d](https://github.com/llm-d/llm-d) is the bigger tent. If you want a small, legible stack you can read the entire source of in an afternoon and run in five minutes, that's inferlet. We track [upstream standardization](docs/COMPATIBILITY.md) (Gateway API Inference Extension, DRA) and follow, not fight.

## Architecture

![inferlet architecture](docs/architecture.svg)

- **`InferenceService` CRD** — declarative model serving: weights source, replicas, resources, engine args, autoscaling bounds. Status shows ready replicas, endpoint, and live prefix-cache hit counters (`kubectl get isvc`).
- **`inferlet-operator`** — reconciles CRDs into engine Deployments + Services. Graceful delete with drain window; secrets mounted via `envFrom`, never logged.
- **`inferlet-gateway`** — OpenAI-compatible reverse proxy. Routing policy: (1) exact prefix-key affinity, (2) least-inflight fallback. Prefix keys are cheap FNV hashes of the first 32 prompt words — no tokenizer in the hot path, 2ms routing budget. Streams (SSE) pass through untouched via a single `ReverseProxy`.
- **Dashboards** — import [`dashboards/grafana-llm-serving.json`](dashboards/grafana-llm-serving.json). SLO is measured **at the gateway** (what clients feel), not per node.

Full detail: [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)

## Install

See [`docs/INSTALL.md`](docs/INSTALL.md) for Helm, plain manifests, and agent-readable cluster install instructions. Compatibility matrix (K8s / vLLM / SGLang versions): [`docs/COMPATIBILITY.md`](docs/COMPATIBILITY.md).

## Benchmarks

Every performance claim ships with methodology, hardware, and all three numbers — before/after quality, latency, cost. See [`docs/BENCHMARKS.md`](docs/BENCHMARKS.md). Prefix-affinity gain on multi-turn chat workloads is the first number we're publishing; the benchmark suite is in `bench/` (P1, in progress).

## Roadmap

| | Feature | Status |
|---|---|---|
| P0 | `InferenceService` CRD (one YAML → one endpoint) | ✅ shipped |
| P0 | OpenAI-compatible gateway + model routing | ✅ shipped |
| P0 | Grafana dashboard (P95, tokens/s, GPU util) | ✅ shipped |
| P1 | Prefix-cache-aware routing | ✅ shipped (benchmark pending) |
| P1 | Queue-depth/latency autoscaling (SLO-driven) | 🚧 in progress |
| P1 | kind demo / Helm chart / CPU-less smoke test | ✅ shipped |
| P2 | Multi-model canary, A/B, quotas & cost attribution | planned |

## Community

- Questions & support: [GitHub Discussions](https://github.com/xxd-ryh/inferlet/discussions)
- Bugs & features: [Issues](https://github.com/xxd-ryh/inferlet/issues) — deploy FAQs (GPU node labels, HPA conflicts, multi-tenant isolation) get collected into the docs
- Contributing: [CONTRIBUTING.md](CONTRIBUTING.md) · Code of Conduct: [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)

## License

[Apache-2.0](LICENSE) — enterprise friendly, no strings.
