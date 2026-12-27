package messagingnats

import (
	"context"

	"github.com/xfrr/go-cqrsify/messaging"
)

// Ensure PubSubEventBus implements EventBus.
var _ messaging.EventBus = (*PubSubEventBus)(nil)

// PubSubEventBus is a NATS core Pub/Sub implementation of EventBus.
type PubSubEventBus struct {
	*PubSubMessageBus
}

func NewPubSubEventBus(
	pubSubPublisher *PubSubMessagePublisher,
	pubSubConsumer *PubSubMessageConsumer,
) *PubSubEventBus {
	return &PubSubEventBus{
		PubSubMessageBus: NewPubSubMessageBus(pubSubPublisher, pubSubConsumer),
	}
}

// Publish implements messaging.EventPublisher.
func (p *PubSubEventBus) Publish(ctx context.Context, events ...messaging.Event) error {
	msgs := make([]messaging.Message, len(events))
	for i, e := range events {
		msgs[i] = e
	}
	return p.PubSubMessageBus.Publish(ctx, msgs...)
}

// Subscribe implements messaging.EventConsumer.
func (p *PubSubEventBus) Subscribe(ctx context.Context, handler messaging.MessageHandler[messaging.Event]) (messaging.UnsubscribeFunc, error) {
	wrappedHandler := messaging.MessageHandlerFn[messaging.Message](func(ctx context.Context, msg messaging.Message) error {
		event, ok := msg.(messaging.Event)
		if !ok {
			return messaging.ErrMessageIsNotEvent
		}
		return handler.Handle(ctx, event)
	})
	return p.PubSubMessageBus.Subscribe(ctx, wrappedHandler)
}
