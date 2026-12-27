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

func ConfigureInMemoryMessageBusAsyncWorkers(workers int) MessageBusOption {
	return func(o *MessageBusConfig) { o.AsyncWorkers = workers }
}

func ConfigureInMemoryMessageBusQueueBufferSize(size int) MessageBusOption {
	return func(o *MessageBusConfig) { o.QueueSize = size }
}

func ConfigureInMemoryMessageBusErrorHandler(h ErrorHandler) MessageBusOption {
	return func(o *MessageBusConfig) { o.ErrorHandler = h }
}

func ConfigureInMemoryMessageBusSubjects(subjects ...string) MessageBusOption {
	return func(o *MessageBusConfig) { o.Subjects = subjects }
}
