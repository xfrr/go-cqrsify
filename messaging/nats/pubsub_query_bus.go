package messagingnats

import (
	"context"

	"github.com/xfrr/go-cqrsify/messaging"
)

// Ensure PubSubQueryBus implements QueryBus.
var _ messaging.QueryBus = (*PubSubQueryBus)(nil)

// PubSubQueryBus is a NATS core Pub/Sub implementation of QueryBus.
type PubSubQueryBus struct {
	*PubSubMessageBus
}

func NewPubSubQueryBus(
	pubSubPublisher *PubSubMessagePublisher,
	pubSubConsumer *PubSubMessageConsumer,
) *PubSubQueryBus {
	return &PubSubQueryBus{
		PubSubMessageBus: NewPubSubMessageBus(pubSubPublisher, pubSubConsumer),
	}
}

func (p *PubSubQueryBus) Request(ctx context.Context, query messaging.Query) (messaging.Message, error) {
	return p.PublishRequest(ctx, query)
}

func (p *PubSubQueryBus) Subscribe(ctx context.Context, h messaging.MessageHandlerWithReply[messaging.Query, messaging.QueryReply]) (messaging.UnsubscribeFunc, error) {
	wrappedHandler := messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.QueryReply](func(ctx context.Context, msg messaging.Message) (messaging.QueryReply, error) {
		query, ok := msg.(messaging.Query)
		if !ok {
			return nil, messaging.ErrMessageIsNotQuery
		}
		return h.Handle(ctx, query)
	})
	return p.SubscribeWithReply(ctx, wrappedHandler)
}
