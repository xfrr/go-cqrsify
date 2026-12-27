package messaging

import "log/slog"

// ErrorHandler defines a function type for handling errors that occur during message processing.
type ErrorHandler interface {
	Handle(msg Message, err error)
}

// ErrorHandlerFunc is a function type that implements the ErrorHandler interface.
type ErrorHandlerFunc func(msg Message, err error)

// Handle calls the ErrorHandlerFunc with the given message and error.
func (f ErrorHandlerFunc) Handle(msg Message, err error) {
	f(msg, err)
}

// DefaultErrorHandler is a basic implementation of ErrorHandler that logs the error using slog.
var DefaultErrorHandler ErrorHandler = ErrorHandlerFunc(func(msg Message, err error) {
	if msg == nil {
		slog.Error("error processing message", slog.Any("error", err))
		return
	}

	slog.Error("error processing message",
		slog.String("message_type", msg.MessageType()),
		slog.String("message_id", msg.MessageID()),
		slog.Any("error", err),
	)
})
