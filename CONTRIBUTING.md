# Contributing

Thanks for helping make inferlet better. Ground rules:

1. **One PR, one concern.** Mixed refactor + feature PRs get bounced.
2. **Performance claims need three numbers** (quality / latency / cost) with reproducible methodology — see docs/BENCHMARKS.md.
3. **No observability, no merge** for behavior changes: new gateway routing or operator logic must emit/update metrics and be covered by tests.
4. **Engine layer stays out.** PRs that reimplement inference belong in vLLM/SGLang upstream.
5. Every gateway route change must keep the **single-variable A/B** property: old mode and new mode must both be selectable (we benchmark by flipping one switch).

## Dev quickstart

```bash
go mod tidy
make build test
helm lint charts/inferlet
make demo   # end-to-end on kind
```

## Good first issues

Look for the `good-first-issue` label — typically docs gaps in deploy FAQs (GPU node labels, HPA conflicts, multi-tenant isolation) collected from real user issues.
