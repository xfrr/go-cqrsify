# go-cqrsify

Lightweight, easy-to-use Go library designed to facilitate the implementation of Domain-Driven Design (DDD), Clean Architecture, Event Sourcing, CQRS, and Event-Driven systems.

[![Build and Test](https://github.com/xfrr/go-cqrsify/actions/workflows/go.yml/badge.svg)](https://github.com/xfrr/go-cqrsify/actions/workflows/go.yml)
[![Codacy Badge](https://app.codacy.com/project/badge/Grade/0ec3a3638a2c4f0792d8356744ffe06d)](https://app.codacy.com/gh/xfrr/go-cqrsify/dashboard?utm_source=gh&utm_medium=referral&utm_content=&utm_campaign=Badge_grade)
[![Codacy Badge](https://app.codacy.com/project/badge/Coverage/0ec3a3638a2c4f0792d8356744ffe06d)](https://app.codacy.com/gh/xfrr/go-cqrsify/dashboard?utm_source=gh&utm_medium=referral&utm_content=&utm_campaign=Badge_coverage)

> [!IMPORTANT]
> This project is in active pre-1.0 development. The public API may evolve until `v1.0.0` is released.

## Modules & Packages

| Package | Description |
| --- | --- |
| `domain` | Aggregates, domain events, history restoration & integrity validation, search criteria, and event-sourced repositories. |
| `domain/inmemory` | Thread-safe generic in-memory repositories with optimistic concurrency control. |
| `domain/policy` | Concurrency-safe, composable business rule policies (`Engine`, `CompositePolicy`, `ConditionalPolicy`). |
| `domain/value-object` | Immutable, self-validating value objects (`Identifier`, `Money`, `Email`, `Address`, `Coordinates`, `DateRange`, etc.). |
| `messaging` | Command, Query, and Event buses (in-memory, HTTP/WS, and NATS Pub/Sub & JetStream). |
| `saga` | Saga orchestration with compensation, retries, PostgreSQL store, and OpenTelemetry hooks. |
| `uow` | Unit of Work abstraction with PostgreSQL transaction support. |
| `pkg/retry` | Configurable retry with backoff, jitter, circuit/rate stoppers, and idempotency deduplication. |

## Getting Started

### Prerequisites

- Go 1.27 or later

### Installation

```bash
go get github.com/xfrr/go-cqrsify
```

## Documentation & Examples

- [Domain Package Guide](./docs/domain.md)
- [Usage Overview](./docs/usage.md)
- [Runnable Examples](./examples)

## Development

```bash
# Run tests
make test

# Run tests with race detector
go test -race ./...

# Run linter
make lint
```

## License

This project is licensed under the MIT License — see the [LICENSE](./LICENSE) file for details.
