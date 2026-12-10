# Compatibility Matrix

inferlet is a scheduling/orchestration layer over engines; upstream moves fast and we **follow, not fight**. This file is the contract we test against; CI runs diff detection against these versions on each release.

## Kubernetes

| inferlet | K8s | Gateway API | Notes |
|---|---|---|---|
| v0.1.x | 1.28 – 1.31 | v1.1 (optional) | CRD + Deployment/Service primitives only; no DRA dependency yet |

## Engines

| inferlet | vLLM | SGLang | Prefix caching | Notes |
|---|---|---|---|---|
| v0.1.x | ≥0.8.x | ≥0.4.x | pass `--enable-prefix-caching` in `engine.args` | gateway affinity works regardless; engine cache makes it pay |

## Accelerators

NVIDIA (CUDA 12.x) is the tested path. AMD (ROCm) and other accelerators: engine images with equivalent support should work — the operator passes resources through and does not assume a device plugin. Report working combos via PR to this file.

## Upstream tracking (risk register)

| Upstream | Risk | Our posture |
|---|---|---|
| Gateway API Inference Extension | standardizes smart routing | adopt as an alternative dataplane when stable; our CRD stays |
| K8s DRA | replaces device-plugin resource passing | track; adopt when GA |
| llm-d / KServe | feature overlap | compete on simplicity + legibility; compatibility-first |
