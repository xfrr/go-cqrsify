package messaging

import (
	"context"
	"fmt"
)

// DispatchCommandRequest sends a command and waits for a typed reply.
func DispatchCommandRequest[R Message](ctx context.Context, dispatcher CommandDispatcherReplier, cmd Command) (R, error) {
	res, err := dispatcher.DispatchRequest(ctx, cmd)
	if err != nil {
		var zero R
		return zero, err
	}

	r, ok := res.(R)
	if !ok {
		var zero R
		return zero, fmt.Errorf("expected response of type %T but got %T", zero, res)
	}

	return r, nil
}
