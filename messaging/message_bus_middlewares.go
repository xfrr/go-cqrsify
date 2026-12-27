package messaging

import (
	"context"
	"fmt"
	"time"
)

// MessageHandlerMiddleware is a middleware for message handlers.
type MessageHandlerMiddleware func(next MessageHandler[Message]) MessageHandler[Message]

// RecoverMiddleware shields the bus from panics in handlers and converts them to errors.
func RecoverMiddleware(cb func(r any)) MessageHandlerMiddleware {
	return func(next MessageHandler[Message]) MessageHandler[Message] {
		return MessageHandlerFn[Message](func(ctx context.Context, msg Message) (err error) {
			defer func() {
				if r := recover(); r != nil {
					if cb != nil {
						cb(r)
					}
					err = fmt.Errorf("handler panicked: %v", r)
				}
			}()
			return next.Handle(ctx, msg)
		})
	}
}

// TimeoutMiddleware enforces a per-message timeout; callers may pass ctx with deadline as well.
func TimeoutMiddleware(d time.Duration) MessageHandlerMiddleware {
	return func(next MessageHandler[Message]) MessageHandler[Message] {
		return MessageHandlerFn[Message](func(ctx context.Context, msg Message) error {
			if _, has := ctx.Deadline(); has || d <= 0 {
				return next.Handle(ctx, msg)
			}
			ctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			return next.Handle(ctx, msg)
		})
	}
}

// RetryBackoffMiddleware retries the handler with exponential backoff on error,
// respecting context cancellation and avoiding sleeping after the last attempt.
func RetryBackoffMiddleware(attempts int, initialDelay time.Duration) MessageHandlerMiddleware {
	return func(next MessageHandler[Message]) MessageHandler[Message] {
		return MessageHandlerFn[Message](func(ctx context.Context, msg Message) error {
			maxAttempts := max(attempts, 1)
			var err error
			delay := initialDelay
			for i := range maxAttempts {
				err = next.Handle(ctx, msg)
				if err == nil || i == maxAttempts-1 {
					return err
				}
				if waitErr := waitWithContext(ctx, delay); waitErr != nil {
					return waitErr
				}
				delay *= 2
			}
			return err
		})
	}
}

func waitWithContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
