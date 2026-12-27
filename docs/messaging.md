# Messaging Package

The `messaging` ecosystem provides CQRS (Commands, Queries) and Event-Driven primitives with pluggable transports and observability:

- `github.com/xfrr/go-cqrsify/messaging`: Core interfaces, `BaseMessage`/`BaseCommand`/`BaseEvent`/`BaseQuery`, in-memory buses, typed routers, middlewares, `Hooks`/`SlogHooks`, and JSON serialization.
- `github.com/xfrr/go-cqrsify/messaging/http`: Standard `net/http` and WebSocket handlers supporting JSON:API (`application/vnd.api+json`) and plain JSON (`application/json`), plus JSON Schema validation.
- `github.com/xfrr/go-cqrsify/messaging/http/gin`: Optional Gin server wrappers (`CommandServer`, `QueryServer`) kept separate so `messaging/http` has zero Gin dependencies.
- `github.com/xfrr/go-cqrsify/messaging/nats`: NATS Core Pub/Sub (with `QueueGroup`) and NATS JetStream (with automatic `Ack`/`Nak`/`Term` classification via `cqrsify/errors` and remote reply error propagation).
- `github.com/xfrr/go-cqrsify/messaging/otel`: OpenTelemetry tracing and metrics middlewares (`TracingMiddleware`, `MetricsMiddleware`) and metadata trace propagation.

## Messages, Commands, Events & Queries

`BaseCommand`, `BaseEvent`, and `BaseQuery` are distinct struct types embedding `BaseMessage` so commands, events, and queries remain strictly isolated at compile time and runtime.

`NewMessage` (and `NewBaseCommand`, `NewBaseEvent`, `NewBaseQuery`) automatically generates a **UUIDv7** identifier when `WithID` is omitted, sets UTC timestamps, and defensively clones metadata maps to prevent concurrent mutation.

```go
type CreateOrder struct {
	messaging.BaseCommand
	Amount int
}

cmd := CreateOrder{
	BaseCommand: messaging.NewBaseCommand(
		"orders.create.v1",
		messaging.WithSource("checkout-api"),
		messaging.WithMetadataKeyValue("tenant", "acme"),
	),
	Amount: 4200,
}
```

## In-Memory Buses

Configure in-memory buses with concise functional options (`WithSubjects`, `WithAsyncWorkers`, `WithQueueSize`, `WithErrorHandler`):

```go
cmdBus := messaging.NewInMemoryCommandBus(
	messaging.WithSubjects("orders.create.v1"),
	messaging.WithAsyncWorkers(4),
	messaging.WithQueueSize(128),
	messaging.WithErrorHandler(messaging.DefaultErrorHandler),
)
defer cmdBus.Close()

unsub, err := messaging.RegisterCommandHandler(ctx, cmdBus,
	messaging.MessageHandlerFn[CreateOrder](func(ctx context.Context, cmd CreateOrder) error {
		// handle command
		return nil
	}),
)
defer unsub()

err = messaging.DispatchCommand(ctx, cmdBus, cmd)
```

For request-reply commands (`CommandBusReplier` / `CommandDispatcherReplier`) and queries (`QueryBus`):

```go
// Command request-reply
reply, err := messaging.DispatchCommandRequest[OrderCreatedReply](ctx, cmdBus, cmd)

// Query request-reply
result, err := messaging.DispatchQuery[GetOrderQuery, OrderReply](ctx, queryBus, qry)

// Event subscription
unsubEvt, err := messaging.RegisterEventHandler(ctx, eventBus, eventHandler)
```

If `WithSubjects` is omitted, handlers subscribe to all message types on that bus.

## Typed Routers

Route multiple message types through a single subscription using typed routers:

```go
cmdRouter := messaging.NewCommandHandlerTypedRouter()
messaging.RegisterCommandHandlerTypedRouter(cmdRouter, "orders.create.v1", createHandler)

cmdReplyRouter := messaging.NewCommandHandlerWithReplyTypedRouter()
_ = messaging.RegisterCommandHandlerWithReplyTypedRouter(cmdReplyRouter, "orders.reserve.v1", reserveHandler)

qryRouter := messaging.NewQueryHandlerTypedRouter()
_ = messaging.RegisterQueryHandlerTypedRouter(qryRouter, "orders.get.v1", getOrderHandler)
```

Each router directly implements `MessageHandler[Command]`, `MessageHandlerWithReply[Command, CommandReply]`, or `MessageHandlerWithReply[Query, QueryReply]` and can be passed directly to `Subscribe` / `SubscribeWithReply`.

## Middlewares, Hooks & OpenTelemetry

Attach middlewares to any bus or NATS consumer via `Use(...)`:

```go
bus.Use(
	messaging.RecoverMiddleware(nil),
	messaging.TimeoutMiddleware(5*time.Second),
	messaging.RetryBackoffMiddleware(3, 100*time.Millisecond),
	messaging.HooksMiddleware(messaging.CombineHooks(
		messaging.SlogHooks(logger),
		customHooks,
	)),
)
```

With the optional `messaging/otel` submodule:

```go
metricsMW, err := messagingotel.MetricsMiddleware(meter)
bus.Use(
	messagingotel.TracingMiddleware(tracer),
	metricsMW,
)
```

## HTTP & WebSocket (`messaging/http` & `messaging/http/gin`)

`messaging/http` provides standard `http.Handler` implementations for fire-and-forget commands (`CommandHandler`), request-reply commands (`CommandWithReplyHandler`), and queries (`QueryHandler`), supporting both JSON:API (`application/vnd.api+json`) and plain JSON (`application/json`):

```go
cmdHandler := messaginghttp.NewCommandHandler(
	cmdBus,
	messaginghttp.WithMaxBodyBytes(1<<20),
	messaginghttp.WithErrorMapper(domainErrorMapper),
)
_ = messaginghttp.RegisterJSONAPICommandDecoder(cmdHandler, "orders.create.v1", decodeCreateOrder)

// Or mount on Gin via the optional messaging/http/gin submodule:
srv := messaginggin.NewCommandServer(
	cmdHandler,
	ginEngine,
	messaginggin.WithRoute("/api/commands"),
)
```

`MessageWebsocketServer` enforces same-origin upgrades by default (configurable via `WithWebsocketCheckOrigin`) and supports graceful shutdown via `Close()`.

## NATS (`messaging/nats`)

Both **NATS Core Pub/Sub** and **NATS JetStream** buses return pointers (`*JetStreamCommandBus`, `*PubSubEventBus`, etc.) and share consistent `*Option` types and `SubjectBuilder`:

```go
publisher, err := messagingnats.NewJetStreamMessagePublisher(
	js,
	"ORDERS",
	messagingnats.WithJetStreamPublishMessageSerializer(serializer),
	messagingnats.WithJetStreamPublishMessageDeserializer(deserializer),
	messagingnats.WithJetStreamPublishMaxReplyWait(5*time.Second),
)

consumer, err := messagingnats.NewJetStreamMessageConsumer(
	ctx,
	js,
	"ORDERS",
	messagingnats.WithJetStreamConsumerMessageDeserializer[jetstream.ConsumerConfig](deserializer),
	messagingnats.WithJetStreamConsumerConfig(jetstream.ConsumerConfig{
		Durable:   "orders_worker",
		AckPolicy: jetstream.AckExplicitPolicy,
	}),
)

cmdBus := messagingnats.NewJetStreamCommandBus(publisher, consumer)
```

Key resilience features in `messaging/nats`:
- **Error classification**: JetStream consumers inspect `cqrsify/errors` (`IsPermanent` → `Term`, `IsRetryable`/`IsTemporary` → `Nak`).
- **Reply error propagation**: Handler errors in `SubscribeWithReply` are sent immediately via the `Cqrsify-Reply-Error` header so callers fail fast instead of waiting for `MaxReplyWait`.
- **Consumer cleanup**: Temporary JetStream reply consumers set `InactiveThreshold` and are deleted automatically when `PublishRequest` returns or `ctx` is canceled.
- **Load balancing**: Pub/Sub consumers support `WithPubSubConsumerQueueGroup("workers")` and default empty subjects to `">"`.
