package messagingnats

import (
	"strings"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/xfrr/go-cqrsify/messaging"
)

const (
	replyHeaderKey      = "Nats-Reply-Subject"
	replyErrorHeaderKey = "Cqrsify-Reply-Error"
)

// Ensure JetStreamMessageBus implements MessageBus and MessageBusReplier.
var (
	_ messaging.MessageBus        = (*JetStreamMessageBus)(nil)
	_ messaging.MessageBusReplier = (*JetStreamMessageBus)(nil)
)

// JetStreamMessageBus is a NATS JetStream implementation of MessageBus and MessageBusReplier.
type JetStreamMessageBus struct {
	*JetStreamMessagePublisher
	*JetStreamMessageConsumer[jetstream.ConsumerConfig]
}

func NewJetStreamMessageBus(
	publisher *JetStreamMessagePublisher,
	consumer *JetStreamMessageConsumer[jetstream.ConsumerConfig],
) *JetStreamMessageBus {
	return &JetStreamMessageBus{
		JetStreamMessagePublisher: publisher,
		JetStreamMessageConsumer:  consumer,
	}
}

// consumerNameFromMessageType generates a consumer name based on the message type.
func consumerNameFromMessageType(msgType string) string {
	// normalize the message type to be used as a consumer name
	// replace dots with underscores
	consumerName := strings.ReplaceAll(msgType, ".", "_")
	return consumerName
}
