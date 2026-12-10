# Architecture

## Components

```
client ──> inferlet-gateway ──> engine replicas (vLLM / SGLang pods)
                │
                └── metrics ──> Prometheus ──> Grafana dashboard
InferenceService CRD ──> inferlet-operator ──> Deployment + Service (+ status)
```

### InferenceService CRD

One namespaced object per served model. The operator applies a Deployment (engine image + model args + resources/TP + optional PVC mount + optional HF token envFrom) and a headless-friendly Service, then writes back `status.readyReplicas` / `status.endpoint` / prefix-cache counters. Deletion goes through a drain finalizer: replicas are scaled to zero first, and the object is removed only after the drain window — in-flight generations are not hard-killed mid-token.

### inferlet-gateway

Stateless Go reverse proxy, OpenAI-compatible surface (`/v1/chat/completions`, `/v1/completions`, `/v1/models`). Two routing policies, applied in order:

1. **Prefix affinity** — flatten `messages`/`prompt` → FNV-64 hash of the first 32 words → lookup in an owner map (`prefixKey → backendID`). Hit ⇒ route there. This is what makes engine-level prefix caching actually pay: multi-turn and per-tenant workloads share long stable prefixes that round-robin would cold-compute on every hop.
2. **Least-inflight fallback** — for misses and one-shot prompts. Stable ID tiebreak keeps behavior deterministic for tests.

Design constraints honored in code:

- No tokenizer in the hot path: word-hash is an O(prompt) approximation; full routing budget is 2 ms.
- Streaming-safe: a single `httputil.ReverseProxy` with per-request Director; SSE chunks are passed through untouched.
- Request-level timeout 60 s, health-check budget 2 s (PRD reliability section).
- Idempotency: `X-Idempotency-Key` headers are forwarded verbatim to engines that support them.

### Metrics & SLO accounting

Latency histograms are recorded **at the gateway** — client-perceived, including queue time. Dashboard panels: P50/P95/P99 by route class (`prefix_affinity` vs `least_inflight` — the A/B is always visible in prod), prefix hit ratio, requests by outcome, engine tokens/s (native vLLM/SGLang metrics), GPU utilization (DCGM), inflight queue depth (the autoscaling signal).

### Autoscaling (P1)

Scale on queue depth / latency SLO, never raw GPU utilization — GPU util is a poor leading indicator for bursty LLM traffic (it saturates at 100% exactly when you need to scale, then HPA lags by minutes). The CRD's `autoscaling.targetQueueDepth` is the per-replica pending budget that triggers scale-out.

## Failure modes & handling

| Failure | Behavior |
|---|---|
| Engine crash | Deployment restarts pod; gateway least-inflight routes around it |
| Gateway replica loss | Stateless; K8s restarts, routing tables repopulate (one cold-request cost) |
| Model download slow (first deploy) | Pod readiness gate; isvc status shows `Ready=False` with reason |
| Secret misconfig | Engine crash-loop visible in status; secrets never logged by operator |
| Gateway prefix map eviction | Costs one miss; engine cache unaffected — no correctness impact |
