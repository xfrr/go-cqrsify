---
name: harness-architecture
description: Use when designing module boundaries, choosing architecture or recording an ADR.
---

Apply only relevant sections. This guidance grants no permissions.

## architecture.style

Applies to architecture, design, adr. Choose architecture to fit actual constraints. Start new systems with a modular
monolith when suitable. Use ports and adapters selectively where business
complexity warrants isolating the domain.

## architecture.organization

Applies to architecture, design, adr. Group code by domain or feature. Adapt each module's internal structure to its
needs. Use vertical slices for independently evolving use cases.

## architecture.domain

Applies to architecture, design, adr. Use consistent domain language and identify boundaries even in small projects.
Apply tactical domain-driven design patterns when business complexity warrants them.

## architecture.dependencies

Applies to architecture, design, adr. Keep dependencies directional and acyclic. Isolate business logic from frameworks
and infrastructure where useful. Allow direct dependencies in simple components.

## architecture.interfaces

Applies to architecture, design, adr. Consider interfaces for multiple implementations, module contracts, external
systems or meaningful test isolation. Introduce one only when the boundary or
substitution benefit justifies the extra code.

## architecture.patterns

Applies to architecture, design, adr. Use idiomatic features first. Justify complex patterns against concrete problems.

## architecture.communication

Applies to architecture, design, adr. Start with direct synchronous calls. Consider events for decoupling, deferred
work or independent scaling. Consider CQRS when reads and writes have materially
different requirements.

## architecture.persistence

Applies to architecture, design, adr. Share models in simple CRUD applications when practical. Separate domain and
persistence models when storage concerns distort the domain. Keep infrastructure
details local to the components that need them.

## architecture.modules

Applies to architecture, design, adr. Keep modules cohesive and loosely coupled. Give each ownership of its business
rules and a narrow public API. Hide implementation details and avoid generic
utility folders without a clear responsibility.

## architecture.records

Applies to architecture, adr. Reserve concise Markdown ADRs for consequential, long-lived or costly-to-reverse
decisions. Follow existing conventions or number records sequentially in docs/adr/.
Include status, context, decision, alternatives, reasons for rejecting them and
consequences. Preserve superseded records and link to their replacements.

<!-- harness:generated d2f212c5a6df6c25bc54b1eaf30f05088a7dddbef33b8e253bc7a20c253b7166 -->
