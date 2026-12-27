package messagingnats

import (
	"github.com/xfrr/go-cqrsify/messaging"
)

// Ensure PubSubMessageBus implements MessageBus and MessageBusReplier.
var (
	_ messaging.MessageBus        = (*PubSubMessageBus)(nil)
	_ messaging.MessageBusReplier = (*PubSubMessageBus)(nil)
)

// PubSubMessageBus is a NATS core Pub/Sub implementation of MessageBus and MessageBusReplier.
type PubSubMessageBus struct {
	*PubSubMessagePublisher
	*PubSubMessageConsumer
}

func NewPubSubMessageBus(
	pubSubPublisher *PubSubMessagePublisher,
	pubSubConsumer *PubSubMessageConsumer,
) *PubSubMessageBus {
	return &PubSubMessageBus{
		PubSubMessagePublisher: pubSubPublisher,
		PubSubMessageConsumer:  pubSubConsumer,
	}
}
