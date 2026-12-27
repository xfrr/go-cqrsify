---
name: harness-documentation
description: Use when writing guides, README files, API examples or release notes.
---

Apply only relevant sections. This guidance grants no permissions.

## docs.purpose

Applies to docs, readme, api, examples, changelog, release, adr. Treat documentation as part of the product. Explain decisions, constraints and
business concepts concisely. Avoid restating obvious code.

## docs.readme

Applies to docs, readme. Keep the README a concise entry point. Cover purpose, prerequisites, setup,
configuration, quick start, examples, development, tests, execution, architecture,
limitations, licensing and contributions as applicable. Link to detailed guides.

## docs.organization

Applies to docs, readme, api, examples, changelog, release, adr. Follow existing conventions. Default to Markdown in docs/ for general guides and
colocate module-specific guidance where useful. Use Mermaid for helpful diagrams.
Avoid empty or unnecessary documentation structures.

## docs.api

Applies to docs, readme, api, examples, changelog, release, adr. Use idiomatic API documentation tools. Explain public behavior, relevant inputs,
results, errors, side effects and constraints. Add clarifying examples and
maintain existing OpenAPI specifications. Avoid repeating signatures.

## docs.examples

Applies to docs, readme, api, examples, changelog, release, adr. Keep examples focused, reproducible and safe with fictional data. Verify them when
feasible and favor runnable examples integrated into tests where supported.

## docs.changelog

Applies to docs, changelog, release. Follow existing release notes conventions. Use Keep a Changelog when introducing a
needed changelog. Record consumer-facing changes, highlighting incompatibilities,
deprecations and migrations. Omit trivial internal changes.

## docs.maintenance

Applies to docs, readme, api, examples, changelog, release, adr. Check links and consistency with code. Keep one authoritative source. Propose
retiring obsolete documents. Automate generation when beneficial and authorized.

<!-- harness:generated 8110f2c856fede17faba3af0eb164bce8585598d515cf04a152465112b8a461b -->
