package messagingnats

import (
	"context"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/xfrr/go-cqrsify/messaging"
)

var _ messaging.QueryBus = (*JetStreamQueryBus)(nil)

// JetStreamQueryBus is a NATS JetStream implementation of QueryBus.
type JetStreamQueryBus struct {
	*JetStreamMessageBus
}

func NewJetStreamQueryBus(
	publisher *JetStreamMessagePublisher,
	consumer *JetStreamMessageConsumer[jetstream.ConsumerConfig],
) *JetStreamQueryBus {
	return &JetStreamQueryBus{
		JetStreamMessageBus: NewJetStreamMessageBus(publisher, consumer),
	}
}

func (p *JetStreamQueryBus) Request(ctx context.Context, query messaging.Query) (messaging.Message, error) {
	return p.PublishRequest(ctx, query)
}

func (p *JetStreamQueryBus) Subscribe(ctx context.Context, h messaging.MessageHandlerWithReply[messaging.Query, messaging.QueryReply]) (messaging.UnsubscribeFunc, error) {
	wrappedHandler := messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.QueryReply](func(ctx context.Context, msg messaging.Message) (messaging.QueryReply, error) {
		query, ok := msg.(messaging.Query)
		if !ok {
			return nil, messaging.ErrMessageIsNotQuery
		}
		return h.Handle(ctx, query)
	})
	return p.SubscribeWithReply(ctx, wrappedHandler)
}
