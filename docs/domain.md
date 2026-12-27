# Domain Package

The `domain` module provides building blocks for Domain-Driven Design (DDD) and Event Sourcing:

- `github.com/xfrr/go-cqrsify/domain`: Aggregates, domain events, history restoration & integrity validation, search criteria, and event-sourced repositories.
- `github.com/xfrr/go-cqrsify/domain/inmemory`: Thread-safe generic in-memory repositories for testing and prototyping.
- `github.com/xfrr/go-cqrsify/domain/policy`: Concurrency-safe, composable business rule policies.
- `github.com/xfrr/go-cqrsify/domain/value-object`: Immutable, self-validating value objects.

## Aggregates & Event Sourcing

Embed `*domain.BaseAggregate[ID]` in your aggregate root. `ID` can be any `comparable` type (`string`, `int`, UUID, or `valueobject.Identifier[T]`).

```go
package order

import "github.com/xfrr/go-cqrsify/domain"

const EventStatusChanged = "order.status_changed"

type StatusChangedEvent struct {
	domain.BaseEvent
	Previous string
	New      string
}

type Order struct {
	*domain.BaseAggregate[string]
	Status string
}

func NewOrder(id string) *Order {
	o := &Order{
		BaseAggregate: domain.NewAggregate(id, "Order"),
		Status:        "init",
	}

	// Register typed event handlers (ID type is inferred automatically).
	domain.HandleEvent(o, EventStatusChanged, func(agg *Order, e StatusChangedEvent) error {
		agg.Status = e.New
		return nil
	})

	return o
}

func (o *Order) ChangeStatus(status string) error {
	evt := StatusChangedEvent{
		BaseEvent: domain.NewEvent(EventStatusChanged, domain.CreateEventAggregateRef(o)),
		Previous:  o.Status,
		New:       status,
	}
	// Applies the event first; records it as uncommitted only if ApplyEvent succeeds.
	return domain.NextEvent(o, evt)
}
```

### Event Lifecycle & History Restoration

- `domain.NextEvent(agg, event)` applies the event via `agg.ApplyEvent(event)` and, if it succeeds, appends it to uncommitted events (`RecordEvent`). If `ApplyEvent` returns an error (or `agg`/`event` is `nil`), the event is not recorded.
- `agg.AggregateEvents()` returns a defensive copy of uncommitted events.
- `agg.CommitEvents()` advances `AggregateVersion()` and clears uncommitted events (releasing backing-array references).
- `domain.RestoreAggregateFromHistory(agg, history)` validates the history with `VerifyHistoryIntegrity` (matching aggregate ID, name, and sequential versions starting at `UncommittedAggregateVersion(agg)+1`), applies every event, and commits them.

#### Sentinel Errors

| Error | Description |
| --- | --- |
| `domain.ErrNilAggregate` | Aggregate argument is `nil`. |
| `domain.ErrNilEvent` | Event argument is `nil`. |
| `domain.ErrEmptyEventHistory` | History slice is empty during verification/restoration. |
| `domain.ErrAggregateIDMismatch` | An event references a different aggregate ID (`errors.Is` supported via `HistoryIntegrityError.Unwrap`). |
| `domain.ErrAggregateNameMismatch` | An event references a different aggregate name (`errors.Is` supported via `HistoryIntegrityError.Unwrap`). |
| `domain.ErrNotFound` | Aggregate was not found in a repository (`errors.Is` matches any `NotFoundError[ID]`). |
| `domain.ErrConcurrencyConflict` | Optimistic concurrency version mismatch while saving events. |

See the runnable [aggregate example](https://github.com/xfrr/go-cqrsify/tree/main/examples/aggregate).

## Repositories & Search Criteria

### Core Interfaces

- `domain.Repository[T Aggregate[ID], ID comparable]`: `Exists`, `Get`, `Save`.
- `domain.VersionedRepository[T VersionedAggregate[ID], ID comparable]`: embeds `Repository[T, ID]` plus `GetVersion` and `ExistsVersion`.
- `domain.SearchableRepository[T Aggregate[ID], ID comparable]`: embeds `Repository[T, ID]` plus `Search(ctx, *SearchCriteriaOptions[ID])`.
- `domain.EventSourcedRepository[T EventSourcedAggregate[ID], ID comparable]`: `Exists`, `Load`, `Save`, `LoadVersion`, `ExistsVersion`.
- `domain.SearchableEventSourcedRepository[T, ID]`: embeds `EventSourcedRepository[T, ID]` plus `Search(ctx, *SearchCriteriaOptions[ID])`.

### EventSourceRepository

`domain.NewEventSourceRepository[ID](store, opts...)` bridges any `domain.EventStore[ID]` to `SearchableEventSourcedRepository`. Use `domain.WithAggregateFactory` so `Search` hydrates your concrete aggregate type instead of `*domain.BaseAggregate[ID]`:

```go
repo := domain.NewEventSourceRepository[string](
	eventStore,
	domain.WithAggregateFactory(func(id, name string) domain.EventSourcedAggregate[string] {
		return NewOrder(id)
	}),
)

criteria := domain.SearchCriteria[string]().
	WithSearchAggregateNames("Order").
	WithSearchAggregateVersions(2)

aggregates, err := repo.Search(ctx, criteria)
```

`SearchCriteriaOptions[ID]` is `nil`-safe: calling `IsEmpty()` or `Matches(agg)` on a `nil` criteria returns `true`.

## In-Memory Repositories

Package `github.com/xfrr/go-cqrsify/domain/inmemory` provides thread-safe generic repositories suitable for unit tests and local development:

```go
// State-based repository
baseRepo := inmemory.NewBaseAggregateRepository[*Order, string]()

// Event-sourced repository with optimistic concurrency control
esRepo := inmemory.NewEventSourcedAggregateRepository[string]()
```

`EventSourcedAggregateRepository.Save`:
- Checks `ctx.Err()` before mutating state.
- Enforces optimistic concurrency: returns `domain.ErrConcurrencyConflict` if the aggregate's base version does not match the stored version or if uncommitted event versions are not sequential.
- Commits events on the aggregate upon success.

## Policies

Package `github.com/xfrr/go-cqrsify/domain/policy` implements the DDD Policy pattern for encapsulating and composing business rules.

```go
package main

import (
	"context"

	"github.com/xfrr/go-cqrsify/domain/policy"
)

type User struct {
	Age      int
	IsActive bool
}

type AgePolicy struct {
	policy.BasePolicy
	MinAge int
}

func (p AgePolicy) Evaluate(_ context.Context, u User) policy.Result {
	if u.Age < p.MinAge {
		return policy.Deny("user is underage", "INSUFFICIENT_AGE")
	}
	return policy.Allow("age requirement met")
}

func checkUser(ctx context.Context, u User) policy.Result {
	engine := policy.NewEngine[User]()
	engine.Register(AgePolicy{
		BasePolicy: policy.NewBasePolicy("age-policy"),
		MinAge:     18,
	})
	return engine.EvaluateAll(ctx, u)
}
```

Key guarantees:
- **Thread-safe & deterministic:** `policy.Engine[T]` protects registration and lookup with `sync.RWMutex` and evaluates policies in deterministic registration order.
- **Composable:** Combine policies with `policy.NewCompositePolicy(name, policy.AND|policy.OR, ...)` or gate them dynamically with `policy.NewConditionalPolicy(name, condition, wrapped)`.
- **Cancellation-aware:** `CompositePolicy` and `ConditionalPolicy` check `ctx.Err()` and return `Deny(..., "CONTEXT_CANCELED")` when canceled.
- **Sentinel errors:** `Engine.Evaluate` wraps `policy.ErrPolicyNotFound` when a policy name is not registered.

See the runnable [policy example](https://github.com/xfrr/go-cqrsify/tree/main/examples/policy).

## Value Objects

Package `github.com/xfrr/go-cqrsify/domain/value-object` (imported as `valueobject`) provides immutable value objects implementing `ValueObject` (`Equals`, `String`, `Validate`):

| Type | Constructor(s) | Notes |
| --- | --- | --- |
| `Identifier[T]` | `NewIdentifier(v, opts...)` | Generic `comparable` ID; supports `WithCustomIdentifierValidation`. |
| `Money` | `NewMoney(amount, currency)`, `NewMoneyFromCents(cents, currency)` | Rejects negative, `NaN`, and `Inf` amounts; `Add`/`Subtract` expose `ErrCurrencyMismatch` and `ErrNegativeAmount`. |
| `Email` | `NewEmail(s)`, `MustNewEmail(s)` | Normalizes (trim + lowercase) and validates format. |
| `Address` | `NewAddress(street, city, state, zip, country)` | Validates all fields; exports `ErrEmpty*` errors. |
| `Coordinates` | `NewCoordinates(lat, lon)` | Rejects out-of-range, `NaN`, and `Inf` values; exports `ErrInvalidLatitude`, `ErrInvalidLongitude`. |
| `DateRange` | `NewDateRange(start, end)` | Day-precision inclusive range; rejects zero dates; `Contains` and `Overlaps` are boundary-inclusive. |
| `PersonName` | `NewPersonName(first, last)` | Trims and validates non-empty names. |
| `PhoneNumber` | `NewPhoneNumber(countryCode, number)` | Validates E.164-like format. |
| `Gender` | `NewGender(v)`, `ParseGender(s)` | Validated enum (`MaleGenderType`, `FemaleGenderType`, `OtherGenderType`). |
| `Sex` | `NewSex(v)`, `ParseSex(s)` | Validated biological sex enum. |

### Validation Errors

Multiple validation failures are returned as `valueobject.MultiValidationError`, which implements `Unwrap() []error` so standard `errors.Is` and `errors.As` work directly:

```go
_, err := valueobject.NewAddress("", "", "CA", "90210", "USA")
if errors.Is(err, valueobject.ErrEmptyStreet) {
	// handle missing street
}
```
