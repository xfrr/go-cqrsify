package messaging

// MessageBusConfig configures an InMemoryMessageBus implementation.
type MessageBusConfig struct {
	AsyncWorkers int // >0 enables async worker pool
	QueueSize    int // channel buffer size when async
	// ErrorHandler handles handler failures (after middleware).
	ErrorHandler ErrorHandler
	// Subjects is a list of subjects the bus listens to. If empty, subscribes to all messages.
	Subjects []string
}

// MessageBusOption is the functional option for configuring InMemoryMessageBus.
type MessageBusOption func(*MessageBusConfig)

// WithAsyncWorkers sets the number of async worker goroutines (>0 enables async mode).
func WithAsyncWorkers(workers int) MessageBusOption {
	return func(o *MessageBusConfig) { o.AsyncWorkers = workers }
}

// WithQueueSize sets the buffered channel size for async message delivery.
func WithQueueSize(size int) MessageBusOption {
	return func(o *MessageBusConfig) { o.QueueSize = size }
}

// WithErrorHandler sets the ErrorHandler invoked when message handling fails.
func WithErrorHandler(h ErrorHandler) MessageBusOption {
	return func(o *MessageBusConfig) { o.ErrorHandler = h }
}

// WithSubjects restricts subscriptions on the bus to the given message types.
// If empty, handlers subscribe to all message types.
func WithSubjects(subjects ...string) MessageBusOption {
	return func(o *MessageBusConfig) { o.Subjects = subjects }
}
