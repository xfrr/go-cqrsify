package messaging

import (
	"context"
	"fmt"
)

var (
	_ CommandBus        = (*InMemoryCommandBus)(nil)
	_ CommandBusReplier = (*InMemoryCommandBus)(nil)
)

// InMemoryCommandBus is an in-memory implementation of CommandBus and CommandBusReplier.
type InMemoryCommandBus struct {
	bus *InMemoryMessageBus
}

func NewInMemoryCommandBus(optFns ...MessageBusConfigConfiger) *InMemoryCommandBus {
	return &InMemoryCommandBus{
		bus: NewInMemoryMessageBus(optFns...),
	}
}

func (b *InMemoryCommandBus) Dispatch(ctx context.Context, commands ...Command) error {
	msgs := make([]Message, len(commands))
	for i, e := range commands {
		msgs[i] = e
	}
	return b.bus.Publish(ctx, msgs...)
}

func (b *InMemoryCommandBus) DispatchRequest(ctx context.Context, cmd Command) (Message, error) {
	return b.bus.PublishRequest(ctx, cmd)
}

func (b *InMemoryCommandBus) Subscribe(ctx context.Context, h MessageHandler[Command]) (UnsubscribeFunc, error) {
	return b.bus.Subscribe(ctx, MessageHandlerFn[Message](func(ctx context.Context, msg Message) error {
		cmd, ok := msg.(Command)
		if !ok {
			return InvalidMessageTypeError{Expected: "messaging.Command", Actual: fmt.Sprintf("%T", msg)}
		}
		return h.Handle(ctx, cmd)
	}))
}

func (b *InMemoryCommandBus) SubscribeWithReply(ctx context.Context, h MessageHandlerWithReply[Command, CommandReply]) (UnsubscribeFunc, error) {
	return b.bus.SubscribeWithReply(ctx, MessageHandlerWithReplyFn[Message, MessageReply](func(ctx context.Context, msg Message) (MessageReply, error) {
		cmd, ok := msg.(Command)
		if !ok {
			return nil, InvalidMessageTypeError{Expected: "messaging.Command", Actual: fmt.Sprintf("%T", msg)}
		}
		return h.Handle(ctx, cmd)
	}))
}

func (b *InMemoryCommandBus) Use(mws ...MessageHandlerMiddleware) {
	b.bus.Use(mws...)
}

func (b *InMemoryCommandBus) Close() error {
	return b.bus.Close()
}
