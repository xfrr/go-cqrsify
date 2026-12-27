package sagaotel_test

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
	"github.com/xfrr/go-cqrsify/saga"
	sagaotel "github.com/xfrr/go-cqrsify/saga/otel"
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
	parentCtx := trace.ContextWithSpanContext(context.Background(), sc)

	meta := sagaotel.InjectTraceContext(parentCtx, nil)
	if meta["traceparent"] == "" {
		t.Fatalf("expected traceparent in metadata, got %v", meta)
	}

	extracted := sagaotel.ExtractTraceContext(context.Background(), meta)
	gotSC := trace.SpanContextFromContext(extracted)
	if !gotSC.IsValid() || gotSC.TraceID() != traceID || gotSC.SpanID() != spanID {
		t.Fatalf("unexpected extracted span context: %+v", gotSC)
	}
}

func TestInstrumentDefinitionAndMetricsHooks(t *testing.T) {
	t.Parallel()

	tracer := tracenoop.NewTracerProvider().Tracer("test")
	meter := noop.NewMeterProvider().Meter("test")

	metricsHooks, err := sagaotel.MetricsHooks(meter)
	if err != nil {
		t.Fatalf("MetricsHooks failed: %v", err)
	}

	compCalled := 0
	def := &saga.Definition{
		Name: "otel-checkout",
		Steps: []saga.Step{
			{
				Name:   "reserve",
				Action: func(_ context.Context, _ *saga.Execution) error { return nil },
				Compensate: func(_ context.Context, _ *saga.Execution) error {
					compCalled++
					return nil
				},
			},
			{
				Name: "charge",
				RetryOptions: retry.Options{
					MaxAttempts: 1,
					Strategy:    retry.ConstantStrategy{Delay: 0},
				},
				Action: func(_ context.Context, _ *saga.Execution) error {
					return errors.New("declined")
				},
			},
		},
	}

	instrumented := sagaotel.InstrumentDefinition(tracer, def)
	coord := saga.NewCoordinator(instrumented, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{
		Hooks: metricsHooks,
	})

	ctx := context.Background()
	id, err := coord.StartAndRun(ctx, nil, sagaotel.InjectTraceContext(ctx, nil))
	if err == nil {
		t.Fatalf("expected error from charge step")
	}
	if compCalled != 1 {
		t.Fatalf("expected 1 compensation call, got %d", compCalled)
	}

	inst, err := coord.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if inst.Status != saga.StatusCompensateSuccess {
		t.Fatalf("expected StatusCompensateSuccess, got %s", inst.Status)
	}
}
