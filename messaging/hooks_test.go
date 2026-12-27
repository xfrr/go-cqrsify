package messaging_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
)

func TestHooksMiddleware_CombineAndSlogHooks(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var events []string
	custom := messaging.Hooks{
		OnHandleStart: func(_ context.Context, msg messaging.Message) {
			events = append(events, "start:"+msg.MessageType())
		},
		OnHandleSuccess: func(_ context.Context, msg messaging.Message, _ time.Duration) {
			events = append(events, "ok:"+msg.MessageType())
		},
		OnHandleError: func(_ context.Context, msg messaging.Message, _ time.Duration, _ error) {
			events = append(events, "err:"+msg.MessageType())
		},
	}

	combined := messaging.CombineHooks(custom, messaging.SlogHooks(logger))
	mw := messaging.HooksMiddleware(combined)

	// Success path
	okHandler := mw(messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
		return nil
	}))
	require.NoError(t, okHandler.Handle(t.Context(), messaging.NewMessage("order.ok", messaging.WithID("id-ok"))))

	// Error path
	wantErr := errors.New("boom")
	errHandler := mw(messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
		return wantErr
	}))
	require.ErrorIs(t, errHandler.Handle(t.Context(), messaging.NewMessage("order.fail", messaging.WithID("id-fail"))), wantErr)

	require.Equal(t, []string{"start:order.ok", "ok:order.ok", "start:order.fail", "err:order.fail"}, events)
	require.Contains(t, buf.String(), "order.ok")
	require.Contains(t, buf.String(), "order.fail")
}
