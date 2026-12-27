package messagingnats

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	cqrsifyerrors "github.com/xfrr/go-cqrsify/errors"
	"github.com/xfrr/go-cqrsify/messaging"
)

func TestIsPermanentHandlingError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"permanent error", cqrsifyerrors.NewPermanentError(errors.New("bad input")), true},
		{"retryable error", cqrsifyerrors.NewRetryableError(errors.New("timeout")), false},
		{"temporary error", cqrsifyerrors.NewTemporaryError(errors.New("busy")), false},
		{"generic unknown error", errors.New("unknown"), false},
		{"not a command", messaging.ErrMessageIsNotCommand, true},
		{"not an event", messaging.ErrMessageIsNotEvent, true},
		{"not a query", messaging.ErrMessageIsNotQuery, true},
		{"invalid message type", messaging.InvalidMessageTypeError{Expected: "A", Actual: "B"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isPermanentHandlingError(tc.err); got != tc.want {
				t.Fatalf("isPermanentHandlingError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestConsumerMiddlewareWrappingOrder(t *testing.T) {
	t.Parallel()

	var order []string
	mw := func(name string) messaging.MessageHandlerMiddleware {
		return func(next messaging.MessageHandler[messaging.Message]) messaging.MessageHandler[messaging.Message] {
			return messaging.MessageHandlerFn[messaging.Message](func(ctx context.Context, msg messaging.Message) error {
				order = append(order, name+":before")
				err := next.Handle(ctx, msg)
				order = append(order, name+":after")
				return err
			})
		}
	}

	jsConsumer := &JetStreamMessageConsumer[jetstream.ConsumerConfig]{}
	jsConsumer.Use(mw("mw1"), mw("mw2"))

	err := jsConsumer.wrap(messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
		order = append(order, "handler")
		return nil
	})).Handle(t.Context(), messaging.NewMessage("evt"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{"mw1:before", "mw2:before", "handler", "mw2:after", "mw1:after"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order[%d] = %q, want %q", i, order[i], want[i])
		}
	}

	psConsumer := &PubSubMessageConsumer{}
	called := false
	psConsumer.Use(func(next messaging.MessageHandler[messaging.Message]) messaging.MessageHandler[messaging.Message] {
		return messaging.MessageHandlerFn[messaging.Message](func(ctx context.Context, msg messaging.Message) error {
			called = true
			return next.Handle(ctx, msg)
		})
	})
	if wrapErr := psConsumer.wrap(messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
		return nil
	})).Handle(t.Context(), messaging.NewMessage("evt")); wrapErr != nil {
		t.Fatalf("unexpected error: %v", wrapErr)
	}
	if !called {
		t.Fatal("expected PubSubMessageConsumer middleware to be called")
	}
}

func TestPubSubConsumerConfig_QueueGroup(t *testing.T) {
	t.Parallel()

	cfg := NewPubSubMessageConsumerConfig(
		WithPubSubConsumerSubject("orders.>"),
		WithPubSubConsumerQueueGroup("order-workers"),
	)
	if cfg.Subject != "orders.>" {
		t.Fatalf("Subject = %q, want orders.>", cfg.Subject)
	}
	if cfg.QueueGroup != "order-workers" {
		t.Fatalf("QueueGroup = %q, want order-workers", cfg.QueueGroup)
	}
}

func TestJetStreamPublisher_GetMessageTTL(t *testing.T) {
	t.Parallel()

	p := &JetStreamMessagePublisher{
		cfg: NewJetStreamMessagePublisherConfig(
			WithJetStreamPublishStreamTTL(10*time.Second),
			WithJetStreamPublishMessageTTL("fast.msg", 2*time.Second),
			WithJetStreamPublishMessageTTL("slow.msg", 30*time.Second),
		),
	}

	if got := p.getMessageTTL(messaging.NewMessage("fast.msg")); got != 2*time.Second {
		t.Fatalf("fast.msg TTL = %v, want 2s", got)
	}
	if got := p.getMessageTTL(messaging.NewMessage("slow.msg")); got != 10*time.Second {
		t.Fatalf("slow.msg TTL = %v, want 10s (capped by StreamTTL)", got)
	}
	if got := p.getMessageTTL(messaging.NewMessage("other.msg")); got != 10*time.Second {
		t.Fatalf("other.msg TTL = %v, want 10s", got)
	}
}
