package messagingnats

import (
	"github.com/xfrr/go-cqrsify/messaging"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

type PubSubMessageConsumerConfig struct {
	// Subject is the NATS subject to subscribe to. If empty, defaults to ">" (all subjects).
	Subject string
	// QueueGroup is an optional NATS queue group name for load-balanced consumption.
	QueueGroup string
	// ErrorHandler is a custom error handler for errors occurring during message consumption.
	ErrorHandler messaging.ErrorHandler
	// Serializer is the message serializer to use for reply messages.
	// If nil, a default JSON serializer is used.
	Serializer messaging.MessageSerializer
	// Deserializer is the message deserializer to use for receiving messages.
	// If nil, a default JSON deserializer is used.
	Deserializer messaging.MessageDeserializer
	// OTELPropagator is the OpenTelemetry propagator for trace
	// propagation using message headers and context.
	OTELPropagator propagation.TextMapPropagator
}

func NewPubSubMessageConsumerConfig(opts ...PubSubConsumerOption) PubSubMessageConsumerConfig {
	cfg := defaultPubSubMessageConsumerConfig()
	for _, opt := range opts {
		opt(cfg)
	}
	return *cfg
}

func defaultPubSubMessageConsumerConfig() *PubSubMessageConsumerConfig {
	return &PubSubMessageConsumerConfig{
		ErrorHandler:   messaging.DefaultErrorHandler,
		Serializer:     messaging.DefaultJSONSerializer,
		Deserializer:   messaging.DefaultJSONDeserializer,
		OTELPropagator: otel.GetTextMapPropagator(),
	}
}

type PubSubConsumerOption func(*PubSubMessageConsumerConfig)

// WithPubSubConsumerErrorHandler sets a custom ErrorHandler for the PubSubMessageConsumer.
func WithPubSubConsumerErrorHandler(eh messaging.ErrorHandler) PubSubConsumerOption {
	return func(cfg *PubSubMessageConsumerConfig) {
		cfg.ErrorHandler = eh
	}
}

// WithPubSubConsumerSubject sets the NATS subject to subscribe to.
func WithPubSubConsumerSubject(subject string) PubSubConsumerOption {
	return func(cfg *PubSubMessageConsumerConfig) {
		cfg.Subject = subject
	}
}

// WithPubSubConsumerQueueGroup sets the NATS queue group for load-balanced consumption.
func WithPubSubConsumerQueueGroup(queueGroup string) PubSubConsumerOption {
	return func(cfg *PubSubMessageConsumerConfig) {
		cfg.QueueGroup = queueGroup
	}
}

// WithPubSubConsumerMessageSerializer sets a custom Serializer for the PubSubMessageConsumer.
func WithPubSubConsumerMessageSerializer(serializer messaging.MessageSerializer) PubSubConsumerOption {
	return func(cfg *PubSubMessageConsumerConfig) {
		cfg.Serializer = serializer
	}
}

// WithPubSubConsumerMessageDeserializer sets a custom Deserializer for the PubSubMessageConsumer.
func WithPubSubConsumerMessageDeserializer(deserializer messaging.MessageDeserializer) PubSubConsumerOption {
	return func(cfg *PubSubMessageConsumerConfig) {
		cfg.Deserializer = deserializer
	}
}

// WithPubSubConsumerOTELPropagator sets the OpenTelemetry propagator for the consumer.
func WithPubSubConsumerOTELPropagator(propagator propagation.TextMapPropagator) PubSubConsumerOption {
	return func(cfg *PubSubMessageConsumerConfig) {
		cfg.OTELPropagator = propagator
	}
}
