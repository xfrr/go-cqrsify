package messaging_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
)

func TestRecoverMiddleware_ReturnsErrorAndUnblocksPublishRequest(t *testing.T) {
	t.Parallel()

	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects("panic.req"),
	)
	var recovered any
	bus.Use(messaging.RecoverMiddleware(func(r any) {
		recovered = r
	}))

	_, err := bus.SubscribeWithReply(
		t.Context(),
		messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.MessageReply](
			func(_ context.Context, _ messaging.Message) (messaging.MessageReply, error) {
				panic("unexpected boom")
			},
		),
	)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	_, err = bus.PublishRequest(ctx, messaging.NewMessage("panic.req"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "unexpected boom")
	require.Equal(t, "unexpected boom", recovered)
}

func TestRecoverMiddleware_NilCallbackDoesNotPanic(t *testing.T) {
	t.Parallel()

	h := messaging.RecoverMiddleware(nil)(messaging.MessageHandlerFn[messaging.Message](
		func(_ context.Context, _ messaging.Message) error {
			panic("boom")
		},
	))

	err := h.Handle(t.Context(), messaging.NewMessage("x"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "boom")
}

func TestRetryBackoffMiddleware_RespectsContextAndSkipsLastSleep(t *testing.T) {
	t.Parallel()

	// 1) Context cancellation during backoff aborts immediately.
	ctx, cancel := context.WithCancel(t.Context())
	var calls atomic.Int32
	h := messaging.RetryBackoffMiddleware(5, 5*time.Second)(messaging.MessageHandlerFn[messaging.Message](
		func(_ context.Context, _ messaging.Message) error {
			if calls.Add(1) == 1 {
				cancel()
			}
			return errors.New("transient")
		},
	))

	start := time.Now()
	err := h.Handle(ctx, messaging.NewMessage("retry.ctx"))
	require.ErrorIs(t, err, context.Canceled)
	require.Less(t, time.Since(start), time.Second)
	require.Equal(t, int32(1), calls.Load())

	// 2) Attempts <= 0 still invokes handler once and does not sleep.
	var zeroCalls atomic.Int32
	wantErr := errors.New("fail once")
	hZero := messaging.RetryBackoffMiddleware(0, 5*time.Second)(messaging.MessageHandlerFn[messaging.Message](
		func(_ context.Context, _ messaging.Message) error {
			zeroCalls.Add(1)
			return wantErr
		},
	))

	start = time.Now()
	err = hZero.Handle(t.Context(), messaging.NewMessage("retry.zero"))
	require.ErrorIs(t, err, wantErr)
	require.Equal(t, int32(1), zeroCalls.Load())
	require.Less(t, time.Since(start), time.Second)
}

func TestInMemoryCommandBus_CommandBusReplierAndWildcard(t *testing.T) {
	t.Parallel()

	// Empty subjects subscribes to all messages (wildcard).
	bus := messaging.NewInMemoryCommandBus()

	_, err := bus.SubscribeWithReply(
		t.Context(),
		messaging.MessageHandlerWithReplyFn[messaging.Command, messaging.CommandReply](
			func(_ context.Context, cmd messaging.Command) (messaging.CommandReply, error) {
				return messaging.NewMessage(cmd.MessageType()+".reply", messaging.WithID(cmd.CommandID())), nil
			},
		),
	)
	require.NoError(t, err)

	reply, err := messaging.Request[messaging.BaseMessage](
		t.Context(),
		bus,
		messaging.NewBaseCommand("order.create", messaging.WithID("cmd-42")),
	)
	require.NoError(t, err)
	require.Equal(t, "order.create.reply", reply.MessageType())
	require.Equal(t, "cmd-42", reply.MessageID())
}
