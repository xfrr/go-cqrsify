package messagingotel_test

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/xfrr/go-cqrsify/messaging"
	messagingotel "github.com/xfrr/go-cqrsify/messaging/otel"
)

func TestTraceContextInjectionAndExtraction(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})

	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	if err != nil {
		t.Fatalf("parse traceID: %v", err)
	}
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	if err != nil {
		t.Fatalf("parse spanID: %v", err)
	}

	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
	ctx := trace.ContextWithSpanContext(t.Context(), sc)

	meta := messagingotel.InjectTraceContext(ctx, nil)
	if meta["traceparent"] == "" {
		t.Fatalf("expected traceparent in metadata, got %v", meta)
	}

	extracted := messagingotel.ExtractTraceContext(t.Context(), meta)
	gotSC := trace.SpanContextFromContext(extracted)
	if gotSC.TraceID() != traceID || gotSC.SpanID() != spanID {
		t.Fatalf("extracted span context = (%s, %s), want (%s, %s)", gotSC.TraceID(), gotSC.SpanID(), traceID, spanID)
	}
}

func TestTracingAndMetricsMiddlewares(t *testing.T) {
	t.Parallel()

	tracer := tracenoop.NewTracerProvider().Tracer("test")
	meter := noop.NewMeterProvider().Meter("test")

	metricsMW, err := messagingotel.MetricsMiddleware(meter)
	if err != nil {
		t.Fatalf("MetricsMiddleware: %v", err)
	}
	tracingMW := messagingotel.TracingMiddleware(tracer)

	bus := messaging.NewInMemoryMessageBus(messaging.WithSubjects("otel.ok", "otel.err"))
	bus.Use(tracingMW, metricsMW)

	wantErr := errors.New("handler failure")
	_, err = bus.Subscribe(t.Context(), messaging.MessageHandlerFn[messaging.Message](
		func(_ context.Context, msg messaging.Message) error {
			if msg.MessageType() == "otel.err" {
				return wantErr
			}
			return nil
		},
	))
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	if pubErr := bus.Publish(t.Context(), messaging.NewMessage("otel.ok", messaging.WithSource("svc"))); pubErr != nil {
		t.Fatalf("Publish(otel.ok): %v", pubErr)
	}
	if pubErr := bus.Publish(t.Context(), messaging.NewMessage("otel.err")); !errors.Is(pubErr, wantErr) {
		t.Fatalf("Publish(otel.err) = %v, want %v", pubErr, wantErr)
	}
}
