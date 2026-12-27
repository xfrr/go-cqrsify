---
name: harness-refactoring
description: Use when refactoring, addressing technical debt, migrating or retiring code.
---

Apply only relevant sections. This guidance grants no permissions.

## refactor.steps

Applies to refactor, debt, migration, deprecation, rewrite. Establish a behavioral baseline with tests. Make small, verifiable changes and
check each significant step. Preserve observable behavior unless a change is
requested. Separate structural and functional changes where practical.

## debt.signals

Applies to refactor, debt, migration, deprecation, rewrite. Look for accidental complexity, overengineering, tight coupling, mixed
responsibilities, duplicated knowledge, gaps in important tests, obsolete or
unnecessary dependencies, dead or abandoned functionality, architectural
inconsistencies, lingering workarounds and outdated documentation.

## debt.priority

Applies to refactor, debt, migration, deprecation, rewrite. Prioritize by defect risk and severity, change frequency, future productivity,
remediation cost versus benefit, and impact on security, performance and
stability. Age alone is insufficient evidence of debt.

## refactor.legacy

Applies to refactor, debt, migration, deprecation, rewrite. Understand historical constraints and preserve consumer compatibility. Introduce
seams for gradual change. Avoid cosmetic modernization. Consider Strangler Fig
when justified.

## refactor.deprecation

Applies to refactor, debt, migration, deprecation, rewrite. Identify dependencies before retirement. Follow project compatibility and
versioning policies. Phase out obsolete features as needed, document alternatives
and migrations, and plan removal once unused.

## refactor.simplification

Applies to refactor, debt, migration, deprecation, rewrite. Consider deletion before abstraction. Remove unnecessary layers and configuration
within scope. Evaluate simpler native alternatives to dependencies. Keep business
rules visible and behavior correct.

<!-- harness:generated db8e2618a2bb6d06e23e35e3ca8803a7deedacbed32f99cc4123b75120b6d8e5 -->
