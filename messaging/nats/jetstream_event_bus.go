package messagingnats

import (
	"context"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/xfrr/go-cqrsify/messaging"
)

var _ messaging.EventBus = (*JetStreamEventBus)(nil)

// JetStreamEventBus is a NATS JetStream implementation of EventBus.
type JetStreamEventBus struct {
	*JetStreamMessageBus
}

func NewJetStreamEventBus(
	publisher *JetStreamMessagePublisher,
	consumer *JetStreamMessageConsumer[jetstream.ConsumerConfig],
) *JetStreamEventBus {
	return &JetStreamEventBus{
		JetStreamMessageBus: NewJetStreamMessageBus(publisher, consumer),
	}
}

// Publish implements messaging.EventPublisher.
func (p *JetStreamEventBus) Publish(ctx context.Context, events ...messaging.Event) error {
	msgs := make([]messaging.Message, len(events))
	for i, e := range events {
		msgs[i] = e
	}
	return p.JetStreamMessageBus.Publish(ctx, msgs...)
}

// Subscribe implements messaging.EventConsumer.
func (p *JetStreamEventBus) Subscribe(ctx context.Context, handler messaging.MessageHandler[messaging.Event]) (messaging.UnsubscribeFunc, error) {
	wrappedHandler := messaging.MessageHandlerFn[messaging.Message](func(ctx context.Context, msg messaging.Message) error {
		event, ok := msg.(messaging.Event)
		if !ok {
			return messaging.ErrMessageIsNotEvent
		}
		return handler.Handle(ctx, event)
	})
	return p.JetStreamMessageBus.Subscribe(ctx, wrappedHandler)
}
