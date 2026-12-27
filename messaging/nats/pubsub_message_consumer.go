package messagingnats

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/nats-io/nats.go"
	"github.com/xfrr/go-cqrsify/messaging"
	"go.opentelemetry.io/otel/propagation"
)

var _ messaging.MessageConsumer = (*PubSubMessageConsumer)(nil)

// PubSubMessageConsumer consumes messages from a NATS subject (core pub/sub).
type PubSubMessageConsumer struct {
	conn *nats.Conn
	cfg  PubSubMessageConsumerConfig

	mu sync.RWMutex
	mw []messaging.MessageHandlerMiddleware
}

func NewPubSubMessageConsumer(
	conn *nats.Conn,
	opts ...PubSubMessageConsumerConfiger,
) (*PubSubMessageConsumer, error) {
	if conn == nil {
		return nil, errors.New("nats connection cannot be nil")
	}

	cfg := NewPubSubMessageConsumerConfig(opts...)

	return &PubSubMessageConsumer{
		conn: conn,
		cfg:  cfg,
	}, nil
}

// Use registers one or more middlewares applied to consumed messages.
func (p *PubSubMessageConsumer) Use(mw ...messaging.MessageHandlerMiddleware) {
	p.mu.Lock()
	p.mw = append(p.mw, mw...)
	p.mu.Unlock()
}

func (p *PubSubMessageConsumer) wrap(h messaging.MessageHandler[messaging.Message]) messaging.MessageHandler[messaging.Message] {
	p.mu.RLock()
	mws := append([]messaging.MessageHandlerMiddleware(nil), p.mw...)
	p.mu.RUnlock()

	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

func (p *PubSubMessageConsumer) subscribeSubject(cb nats.MsgHandler) (string, *nats.Subscription, error) {
	subject := p.cfg.Subject
	if subject == "" {
		subject = ">"
	}
	if p.cfg.QueueGroup != "" {
		sub, err := p.conn.QueueSubscribe(subject, p.cfg.QueueGroup, cb)
		return subject, sub, err
	}
	sub, err := p.conn.Subscribe(subject, cb)
	return subject, sub, err
}

// Subscribe implements messaging.MessageConsumer.
func (p *PubSubMessageConsumer) Subscribe(
	ctx context.Context,
	handler messaging.MessageHandler[messaging.Message],
) (messaging.UnsubscribeFunc, error) {
	if handler == nil {
		return nil, errors.New("handler cannot be nil")
	}

	subject, sub, err := p.subscribeSubject(p.handleMessage(ctx, handler))
	if err != nil {
		return nil, fmt.Errorf("failed to subscribe to subject %q: %w", subject, err)
	}
	return p.unsubscribeFn(subject, sub), nil
}

// SubscribeWithReply implements messaging.MessageConsumerReplier.
func (p *PubSubMessageConsumer) SubscribeWithReply(
	ctx context.Context,
	handler messaging.MessageHandlerWithReply[messaging.Message, messaging.Message],
) (messaging.UnsubscribeFunc, error) {
	if handler == nil {
		return nil, errors.New("handler cannot be nil")
	}

	subject, sub, err := p.subscribeSubject(p.handleMessageWithReply(ctx, handler))
	if err != nil {
		return nil, fmt.Errorf("failed to subscribe to subject %q: %w", subject, err)
	}
	return p.unsubscribeFn(subject, sub), nil
}

func (p *PubSubMessageConsumer) handleMessage(
	ctx context.Context,
	handler messaging.MessageHandler[messaging.Message],
) nats.MsgHandler {
	return func(nm *nats.Msg) {
		m := p.deserialize(nm)
		if m == nil {
			return
		}

		msgCtx := p.propagateTracingContext(ctx, nm)
		if err := p.wrap(handler).Handle(msgCtx, m); err != nil {
			p.errHandle(m, fmt.Errorf("failed to handle message: %w", err))
			return
		}
	}
}

func (p *PubSubMessageConsumer) handleMessageWithReply(
	ctx context.Context,
	handler messaging.MessageHandlerWithReply[messaging.Message, messaging.Message],
) nats.MsgHandler {
	return func(nm *nats.Msg) {
		m := p.deserialize(nm)
		if m == nil {
			return
		}

		msgCtx := p.propagateTracingContext(ctx, nm)
		reply, err := handler.Handle(msgCtx, m)
		if err != nil {
			p.errHandle(m, fmt.Errorf("failed to handle message: %w", err))
			p.sendErrorReply(msgCtx, nm, err)
			return
		}
		if reply == nil {
			nilErr := errors.New("handler returned nil reply")
			p.errHandle(m, nilErr)
			p.sendErrorReply(msgCtx, nm, nilErr)
			return
		}

		if replyErr := p.sendReply(msgCtx, nm, reply); replyErr != nil {
			return
		}
	}
}

func (p *PubSubMessageConsumer) sendErrorReply(msgCtx context.Context, nm *nats.Msg, handleErr error) {
	if nm.Reply == "" {
		return
	}
	headers := nats.Header{
		replyErrorHeaderKey: []string{handleErr.Error()},
	}
	if p.cfg.OTELPropagator != nil {
		p.cfg.OTELPropagator.Inject(msgCtx, propagation.HeaderCarrier(headers))
	}
	_ = nm.RespondMsg(&nats.Msg{
		Subject: nm.Reply,
		Header:  headers,
	})
}

// sendReply serializes the reply, injects tracing headers and sends the reply message;
// it reports errors via errAndTerm and returns a non-nil error when something failed.
func (p *PubSubMessageConsumer) sendReply(msgCtx context.Context, nm *nats.Msg, reply messaging.Message) error {
	data, serr := p.cfg.Serializer.Serialize(reply)
	if serr != nil {
		p.errHandle(reply, fmt.Errorf("failed to serialize reply message: %w", serr))
		return serr
	}

	if nm.Reply == "" {
		p.errHandle(reply, errors.New("no reply subject on incoming message"))
		return errors.New("no reply subject on incoming message")
	}

	headers := nats.Header{}
	if p.cfg.OTELPropagator != nil {
		p.cfg.OTELPropagator.Inject(msgCtx, propagation.HeaderCarrier(headers))
	}

	if respondErr := nm.RespondMsg(&nats.Msg{
		Subject: nm.Reply,
		Data:    data,
		Header:  headers,
	}); respondErr != nil {
		p.errHandle(reply, fmt.Errorf("failed to send reply message: %w", respondErr))
		return respondErr
	}

	return nil
}

func (p *PubSubMessageConsumer) unsubscribeFn(subject string, sub *nats.Subscription) messaging.UnsubscribeFunc {
	return func() error {
		if err := sub.Drain(); err != nil {
			return fmt.Errorf("failed to unsubscribe from subject %q: %w", subject, err)
		}
		return nil
	}
}

func (p *PubSubMessageConsumer) deserialize(nm *nats.Msg) messaging.Message {
	m, err := p.cfg.Deserializer.Deserialize(nm.Data)
	if err != nil {
		p.errHandle(nil, fmt.Errorf("failed to deserialize message: %w", err))
		return nil
	}
	if m == nil {
		p.errHandle(nil, errors.New("nil message after deserialization"))
		return nil
	}
	return m
}

func (p *PubSubMessageConsumer) propagateTracingContext(parent context.Context, nm *nats.Msg) context.Context {
	if p.cfg.OTELPropagator == nil {
		return parent
	}
	return p.cfg.OTELPropagator.Extract(parent, propagation.HeaderCarrier(nm.Header))
}

func (p *PubSubMessageConsumer) errHandle(msg messaging.Message, err error) {
	if p.cfg.ErrorHandler != nil {
		p.cfg.ErrorHandler.Handle(msg, err)
	}
}
