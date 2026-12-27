# Usage

This guide introduces the main modules of `go-cqrsify`. Complete runnable programs are available in the [examples](https://github.com/xfrr/go-cqrsify/tree/main/examples) directory.

## Domain

Read the full [Domain Package Guide](domain.md) for API details, error handling, and patterns covering:

- [Aggregates & Event Sourcing](domain.md#aggregates--event-sourcing) — see [examples/aggregate](https://github.com/xfrr/go-cqrsify/tree/main/examples/aggregate)
- [Repositories & Search Criteria](domain.md#repositories--search-criteria)
- [In-Memory Repositories](domain.md#in-memory-repositories)
- [Policies](domain.md#policies) — see [examples/policy](https://github.com/xfrr/go-cqrsify/tree/main/examples/policy)
- [Value Objects](domain.md#value-objects)

## Messaging (CQRS & Event-Driven)

Read the full [Messaging Package Guide](messaging.md) for API details, middlewares, observability, HTTP/Gin, and NATS patterns:

- **Commands:** Check [examples/command](https://github.com/xfrr/go-cqrsify/tree/main/examples/command) and [examples/command-http-server](https://github.com/xfrr/go-cqrsify/tree/main/examples/command-http-server).
- **Queries:** Check [examples/query](https://github.com/xfrr/go-cqrsify/tree/main/examples/query) and [examples/query-http-server](https://github.com/xfrr/go-cqrsify/tree/main/examples/query-http-server).
- **Events:** Check [examples/event](https://github.com/xfrr/go-cqrsify/tree/main/examples/event).
- **NATS (Pub/Sub & JetStream):** Check [examples/nats](https://github.com/xfrr/go-cqrsify/tree/main/examples/nats).

## Orchestration & Persistence

- **Sagas:** Check [examples/saga](https://github.com/xfrr/go-cqrsify/tree/main/examples/saga).
- **Unit of Work (UoW):** Check [examples/uow](https://github.com/xfrr/go-cqrsify/tree/main/examples/uow).

## Utilities

- **Retry Backoff:** Check [examples/retry-backoff](https://github.com/xfrr/go-cqrsify/tree/main/examples/retry-backoff) and [pkg/retry/README.md](https://github.com/xfrr/go-cqrsify/blob/main/pkg/retry/README.md).
