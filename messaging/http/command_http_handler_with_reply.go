package messaginghttp

import (
	"context"
	"fmt"

	"github.com/xfrr/go-cqrsify/messaging"
	"github.com/xfrr/go-cqrsify/pkg/apix"
)

// CommandWithReplyHandler is an HTTP handler for dispatching commands that return a reply.
type CommandWithReplyHandler = MessageWithReplyHandler

type commandDispatcherReplierWrapper struct {
	dispatcher messaging.CommandDispatcherReplier
}

func (w *commandDispatcherReplierWrapper) PublishRequest(ctx context.Context, msg messaging.Message) (messaging.Message, error) {
	cmd, ok := msg.(messaging.Command)
	if !ok {
		return nil, messaging.InvalidMessageTypeError{
			Expected: "messaging.Command",
			Actual:   fmt.Sprintf("%T", msg),
		}
	}
	return w.dispatcher.DispatchRequest(ctx, cmd)
}

// NewCommandWithReplyHandler creates a new CommandWithReplyHandler backed by a CommandDispatcherReplier.
func NewCommandWithReplyHandler(
	dispatcher messaging.CommandDispatcherReplier,
	opts ...MessageHandlerWithReplyOption,
) *CommandWithReplyHandler {
	return NewMessageWithReplyHandler(&commandDispatcherReplierWrapper{dispatcher: dispatcher}, opts...)
}

// RegisterJSONAPICommandWithReplyDecoder registers a JSON:API command decoder on a CommandWithReplyHandler.
func RegisterJSONAPICommandWithReplyDecoder[A any](
	handler *CommandWithReplyHandler,
	msgType string,
	decodeFunc func(context.Context, apix.SingleDocument[A]) (messaging.Command, error),
) error {
	return RegisterJSONSingleDocumentMessageDecoder(&handler.inner, msgType, func(ctx context.Context, sd apix.SingleDocument[A]) (messaging.Message, error) {
		return decodeFunc(ctx, sd)
	})
}

// RegisterJSONCommandWithReplyDecoder registers a plain application/json command decoder on a CommandWithReplyHandler.
func RegisterJSONCommandWithReplyDecoder[P any](
	handler *CommandWithReplyHandler,
	msgType string,
	decodeFunc func(context.Context, messaging.JSONMessage[P]) (messaging.Command, error),
) error {
	return RegisterJSONMessageDecoder(&handler.inner, msgType, func(ctx context.Context, jm messaging.JSONMessage[P]) (messaging.Message, error) {
		return decodeFunc(ctx, jm)
	})
}
