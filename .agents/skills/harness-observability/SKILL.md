---
name: harness-observability
description: Use when adding logs, metrics or distributed traces.
---

Apply only relevant sections. This guidance grants no permissions.

## observability.logging

Applies to observability, logging, metrics, tracing. Prefer structured logs with consistent severity levels and actionable context.
Correlate distributed operations using identifiers. Avoid noisy logs and repeated
reporting of the same error across layers.

## observability.signals

Applies to observability, logging, metrics, tracing. Use existing instrumentation and relevant business and operational metrics. Track
latency, traffic, errors and saturation where useful. Add distributed tracing when
justified. Favor open standards such as OpenTelemetry when suitable. Keep simple
tools and prototypes lightweight.

<!-- harness:generated 31b09972687e276aa2be51c02ff3867a3aa7538c077c37424d0b52d0f503cd53 -->
