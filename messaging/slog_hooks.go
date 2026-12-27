package messaging

import (
	"context"
	"log/slog"
	"os"
	"time"
)

// SlogHooks returns a Hooks adapter that emits structured logs via slog.Logger
// without logging message payloads.
func SlogHooks(logger *slog.Logger) Hooks {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}

	return Hooks{
		OnHandleStart: func(ctx context.Context, msg Message) {
			logger.DebugContext(ctx, "handling message",
				slog.String("message_type", msg.MessageType()),
				slog.String("message_id", msg.MessageID()),
			)
		},
		OnHandleSuccess: func(ctx context.Context, msg Message, duration time.Duration) {
			logger.InfoContext(ctx, "message handled",
				slog.String("message_type", msg.MessageType()),
				slog.String("message_id", msg.MessageID()),
				slog.Duration("duration", duration),
			)
		},
		OnHandleError: func(ctx context.Context, msg Message, duration time.Duration, err error) {
			logger.ErrorContext(ctx, "message handling failed",
				slog.String("message_type", msg.MessageType()),
				slog.String("message_id", msg.MessageID()),
				slog.Duration("duration", duration),
				slog.Any("error", err),
			)
		},
	}
}
