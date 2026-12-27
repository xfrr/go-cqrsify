package messaging

import (
	"log/slog"
	"os"
)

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

// NewSlogErrorHandler returns an ErrorHandler that logs failures using the given slog.Logger.
func NewSlogErrorHandler(logger *slog.Logger) ErrorHandler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	return ErrorHandlerFunc(func(msg Message, err error) {
		if msg == nil {
			logger.Error("error processing message", slog.Any("error", err))
			return
		}

		logger.Error("error processing message",
			slog.String("message_type", msg.MessageType()),
			slog.String("message_id", msg.MessageID()),
			slog.Any("error", err),
		)
	})
}

// DefaultErrorHandler is a basic implementation of ErrorHandler that logs the error using slog.
var DefaultErrorHandler = NewSlogErrorHandler(slog.New(slog.NewTextHandler(os.Stderr, nil)))
