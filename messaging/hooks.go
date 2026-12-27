package messaging

import (
	"context"
	"time"
)

// Hooks provides lifecycle callbacks for observing message handling.
type Hooks struct {
	// OnHandleStart is called immediately before a handler executes.
	OnHandleStart func(ctx context.Context, msg Message)
	// OnHandleSuccess is called when a handler completes without error.
	OnHandleSuccess func(ctx context.Context, msg Message, duration time.Duration)
	// OnHandleError is called when a handler returns a non-nil error.
	OnHandleError func(ctx context.Context, msg Message, duration time.Duration, err error)
}

// CombineHooks merges multiple Hooks structs into one, invoking each non-nil callback in order.
func CombineHooks(list ...Hooks) Hooks {
	hooks := append([]Hooks(nil), list...)
	return Hooks{
		OnHandleStart: func(ctx context.Context, msg Message) {
			for _, h := range hooks {
				if h.OnHandleStart != nil {
					h.OnHandleStart(ctx, msg)
				}
			}
		},
		OnHandleSuccess: func(ctx context.Context, msg Message, d time.Duration) {
			for _, h := range hooks {
				if h.OnHandleSuccess != nil {
					h.OnHandleSuccess(ctx, msg, d)
				}
			}
		},
		OnHandleError: func(ctx context.Context, msg Message, d time.Duration, err error) {
			for _, h := range hooks {
				if h.OnHandleError != nil {
					h.OnHandleError(ctx, msg, d, err)
				}
			}
		},
	}
}

// HooksMiddleware wraps a message handler to invoke the configured Hooks callbacks.
func HooksMiddleware(hooks Hooks) MessageHandlerMiddleware {
	return func(next MessageHandler[Message]) MessageHandler[Message] {
		return MessageHandlerFn[Message](func(ctx context.Context, msg Message) error {
			if hooks.OnHandleStart != nil {
				hooks.OnHandleStart(ctx, msg)
			}

			start := time.Now()
			err := next.Handle(ctx, msg)
			duration := time.Since(start)

			if err != nil {
				if hooks.OnHandleError != nil {
					hooks.OnHandleError(ctx, msg, duration, err)
				}
				return err
			}

			if hooks.OnHandleSuccess != nil {
				hooks.OnHandleSuccess(ctx, msg, duration)
			}
			return nil
		})
	}
}
