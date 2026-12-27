---
name: harness-performance
description: Use when profiling, tuning queries, caching or working on concurrency.
---

Apply only relevant sections. This guidance grants no permissions.

## performance.optimization

Applies to performance, database, cache, concurrency. Consider time and space complexity. Measure bottlenecks before major optimizations
and compare results afterward. Preserve maintainability when gains are negligible.

## performance.database

Applies to performance, database. Avoid N+1 patterns, redundant operations and unnecessary data retrieval. Consider
pagination for large results and batching when beneficial. Base indexes on actual
query patterns and inspect execution plans for significant bottlenecks.

## performance.cache

Applies to performance, cache. Cache only for demonstrated benefits or justified requirements. Define
invalidation, lifetime and memory bounds. Evaluate stale data risks to correctness
and require a concrete need for distributed caching.

## performance.concurrency

Applies to performance, concurrency. Use concurrency for concrete benefits. Bound parallelism and manage races,
deadlocks and shared resources. Support cancellation and cleanup, avoid blocking
asynchronous execution and apply backpressure where needed.

<!-- harness:generated 21180ef42a4fcaad9428377904698c62a70c6ead67bda396699b436baa8ec508 -->
