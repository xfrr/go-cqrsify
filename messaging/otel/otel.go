package messagingotel

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/xfrr/go-cqrsify/messaging"
)

const instrumentationName = "github.com/xfrr/go-cqrsify/messaging/otel"

// MetadataCarrier adapts a message metadata map to OpenTelemetry's TextMapCarrier.
type MetadataCarrier map[string]string

func (c MetadataCarrier) Get(key string) string { return c[key] }
func (c MetadataCarrier) Set(key, val string)   { c[key] = val }
func (c MetadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// InjectTraceContext injects the active OpenTelemetry trace context into metadata
// (creating a new map if metadata is nil) so messages preserve trace correlation across boundaries.
func InjectTraceContext(ctx context.Context, metadata map[string]string) map[string]string {
	if metadata == nil {
		metadata = map[string]string{}
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.TextMapCarrier(MetadataCarrier(metadata)))
	return metadata
}

// ExtractTraceContext extracts a parent OpenTelemetry trace context from message metadata.
func ExtractTraceContext(ctx context.Context, metadata map[string]string) context.Context {
	if len(metadata) == 0 {
		return ctx
	}
	return otel.GetTextMapPropagator().Extract(ctx, propagation.TextMapCarrier(MetadataCarrier(metadata)))
}

// TracingMiddleware wraps message handlers in an OpenTelemetry span, extracting parent trace
// context from message metadata when no active span exists on ctx.
func TracingMiddleware(tracer trace.Tracer) messaging.MessageHandlerMiddleware {
	if tracer == nil {
		tracer = otel.Tracer(instrumentationName)
	}
	return func(next messaging.MessageHandler[messaging.Message]) messaging.MessageHandler[messaging.Message] {
		return messaging.MessageHandlerFn[messaging.Message](func(ctx context.Context, msg messaging.Message) error {
			parentCtx := ctx
			if !trace.SpanContextFromContext(ctx).IsValid() {
				parentCtx = ExtractTraceContext(ctx, msg.MessageMetadata())
			}

			attrs := []attribute.KeyValue{
				attribute.String("messaging.message.type", msg.MessageType()),
				attribute.String("messaging.message.id", msg.MessageID()),
			}
			if src := msg.MessageSource(); src != "" {
				attrs = append(attrs, attribute.String("messaging.message.source", src))
			}

			spanCtx, span := tracer.Start(parentCtx, "messaging.handle."+msg.MessageType(), trace.WithAttributes(attrs...))
			defer span.End()

			err := next.Handle(spanCtx, msg)
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
				return err
			}
			span.SetStatus(codes.Ok, "")
			return nil
		})
	}
}

// MetricsMiddleware creates a MessageHandlerMiddleware that records handled message counts
// and handling latency histograms via OpenTelemetry metrics.
func MetricsMiddleware(meter metric.Meter) (messaging.MessageHandlerMiddleware, error) {
	if meter == nil {
		meter = otel.Meter(instrumentationName)
	}

	handledCounter, err := meter.Int64Counter(
		"messaging.handled.total",
		metric.WithDescription("Total number of handled messages"),
	)
	if err != nil {
		return nil, err
	}

	durationHist, err := meter.Float64Histogram(
		"messaging.handle.duration",
		metric.WithDescription("Duration of message handler execution in seconds"),
		metric.WithUnit("s"),
	)
	if err != nil {
		return nil, err
	}

	return func(next messaging.MessageHandler[messaging.Message]) messaging.MessageHandler[messaging.Message] {
		return messaging.MessageHandlerFn[messaging.Message](func(ctx context.Context, msg messaging.Message) error {
			start := time.Now()
			handleErr := next.Handle(ctx, msg)
			duration := time.Since(start).Seconds()

			status := "ok"
			if handleErr != nil {
				status = "error"
			}

			attrs := metric.WithAttributes(
				attribute.String("messaging.message.type", msg.MessageType()),
				attribute.String("messaging.status", status),
			)
			handledCounter.Add(ctx, 1, attrs)
			durationHist.Record(ctx, duration, attrs)
			return handleErr
		})
	}, nil
}
