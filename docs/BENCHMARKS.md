# Benchmarks

Rule: **every claim ships with all three numbers** — quality, latency, cost — plus hardware and methodology. No methodology, no claim.

## Benchmark 1 — Prefix-affinity routing on multi-turn chat (P1)

**Hypothesis:** routing by prompt-prefix affinity increases engine KV-cache prefix hit rate versus round-robin, which reduces TTFT and tokens/s cost per request for multi-turn workloads.

- **Workload:** ShareGPT-format multi-turn traces, 10-turn conversations, common system prompt per tenant.
- **Hardware:** 4× A100-80G (single node), vLLM 0.8.5, Qwen2.5-32B-Instruct, TP=1 per replica, 3 replicas. *(placeholder until design-partner hardware runs land)*
- **Comparison:** inferlet gateway (prefix affinity ON) vs same gateway (round-robin mode) — single-variable A/B.
- **Metrics:** TTFT P50/P95, per-replica prefix-cache hit ratio (from `vllm:gpu_prefix_cache_hits_total`), goodput (req/s meeting TTFT SLO ≤ 2s).

| Metric | Round-robin | Prefix affinity | Delta |
|---|---|---|---|
| Prefix cache hit ratio | TBD | TBD | TBD |
| TTFT P95 | TBD | TBD | TBD |
| Goodput @ TTFT≤2s | TBD | TBD | TBD |

**Status: benchmark suite in `bench/` in progress.** We will not publish marketing numbers before the harness is reproducible via `make bench` on declared hardware.

## How to reproduce (once shipped)

```bash
make bench   # runs load generator + collects engine/gateway metrics + writes reports/
```

## What we refuse to do

- Publish throughput numbers without hardware spec and reproducible commands.
- Compare against other projects' numbers measured on different hardware without labeling it as such.
- Report one metric (e.g. tokens/s) while hiding latency or cost deltas — single-number optimization claims are treated as invalid.
