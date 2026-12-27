package messagingnats

import (
	"context"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/xfrr/go-cqrsify/messaging"
)

var _ messaging.MessageBus = (*JetStreamMessageBus)(nil)

type JetStreamEventBus struct {
	JetStreamMessageBus
}

func NewJetStreamEventBus(
	publisher *JetStreamMessagePublisher,
	consumer *JetStreamMessageConsumer[jetstream.ConsumerConfig],
) JetStreamEventBus {
	jmb := NewJetStreamMessageBus(publisher, consumer)
	return JetStreamEventBus{
		JetStreamMessageBus: jmb,
	}
}

// Publish implements messaging.MessageBus.
func (p JetStreamEventBus) Publish(ctx context.Context, events ...messaging.Event) error {
	msgs := make([]messaging.Message, len(events))
	for i, e := range events {
		msgs[i] = e
	}
	return p.JetStreamMessageBus.Publish(ctx, msgs...)
}

// Subscribe implements messaging.MessageBus.
func (p JetStreamEventBus) Subscribe(ctx context.Context, handler messaging.MessageHandler[messaging.Event]) (messaging.UnsubscribeFunc, error) {
	wrappedHandler := messaging.MessageHandlerFn[messaging.Message](func(ctx context.Context, msg messaging.Message) error {
		event, ok := msg.(messaging.Event)
		if !ok {
			return messaging.ErrMessageIsNotEvent
		}
		return handler.Handle(ctx, event)
	})
	return p.JetStreamMessageBus.Subscribe(ctx, wrappedHandler)
}
