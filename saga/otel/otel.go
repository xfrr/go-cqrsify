package sagaotel

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/xfrr/go-cqrsify/saga"
)

const instrumentationName = "github.com/xfrr/go-cqrsify/saga/otel"

// MetadataCarrier adapts a saga Instance.Metadata map to OpenTelemetry's TextMapCarrier.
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
// (creating a new map if metadata is nil) so distributed sagas preserve trace correlation across nodes.
func InjectTraceContext(ctx context.Context, metadata map[string]string) map[string]string {
	if metadata == nil {
		metadata = map[string]string{}
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.TextMapCarrier(MetadataCarrier(metadata)))
	return metadata
}

// ExtractTraceContext extracts a parent OpenTelemetry trace context from saga Instance.Metadata.
func ExtractTraceContext(ctx context.Context, metadata map[string]string) context.Context {
	if len(metadata) == 0 {
		return ctx
	}
	return otel.GetTextMapPropagator().Extract(ctx, propagation.TextMapCarrier(MetadataCarrier(metadata)))
}

// WrapAction wraps a saga.StepAction in an OpenTelemetry span, linking to any trace context
// propagated in Instance.Metadata and recording errors without logging sensitive payloads.
func WrapAction(tracer trace.Tracer, stepName string, action saga.StepAction) saga.StepAction {
	if action == nil {
		return nil
	}
	if tracer == nil {
		tracer = otel.Tracer(instrumentationName)
	}
	return func(ctx context.Context, ex *saga.Execution) error {
		parentCtx := ctx
		if !trace.SpanContextFromContext(ctx).IsValid() && ex.Instance != nil {
			parentCtx = ExtractTraceContext(ctx, ex.Instance.Metadata)
		}

		attrs := []attribute.KeyValue{
			attribute.String("saga.id", ex.SagaID),
			attribute.String("saga.step.name", stepName),
			attribute.Int("saga.step.index", ex.StepIndex),
			attribute.String("saga.step.kind", "action"),
		}
		if ex.Def != nil {
			attrs = append(attrs, attribute.String("saga.name", ex.Def.Name))
		}
		if ex.Instance != nil && ex.StepIndex >= 0 && ex.StepIndex < len(ex.Instance.Steps) {
			attrs = append(attrs, attribute.Int("saga.step.attempt", ex.Instance.Steps[ex.StepIndex].Attempt))
		}

		spanCtx, span := tracer.Start(parentCtx, "saga.step."+stepName, trace.WithAttributes(attrs...))
		defer span.End()

		err := action(spanCtx, ex)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		} else {
			span.SetStatus(codes.Ok, "")
		}
		return err
	}
}

// WrapCompensation wraps a saga.StepCompensation in an OpenTelemetry span.
func WrapCompensation(tracer trace.Tracer, stepName string, comp saga.StepCompensation) saga.StepCompensation {
	if comp == nil {
		return nil
	}
	if tracer == nil {
		tracer = otel.Tracer(instrumentationName)
	}
	return func(ctx context.Context, ex *saga.Execution) error {
		parentCtx := ctx
		if !trace.SpanContextFromContext(ctx).IsValid() && ex.Instance != nil {
			parentCtx = ExtractTraceContext(ctx, ex.Instance.Metadata)
		}

		attrs := []attribute.KeyValue{
			attribute.String("saga.id", ex.SagaID),
			attribute.String("saga.step.name", stepName),
			attribute.Int("saga.step.index", ex.StepIndex),
			attribute.String("saga.step.kind", "compensation"),
		}
		if ex.Def != nil {
			attrs = append(attrs, attribute.String("saga.name", ex.Def.Name))
		}
		if ex.Instance != nil && ex.StepIndex >= 0 && ex.StepIndex < len(ex.Instance.Steps) {
			attrs = append(attrs, attribute.Int("saga.step.compensation_attempt", ex.Instance.Steps[ex.StepIndex].CompensationAttempt))
		}

		spanCtx, span := tracer.Start(parentCtx, "saga.compensate."+stepName, trace.WithAttributes(attrs...))
		defer span.End()

		err := comp(spanCtx, ex)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		} else {
			span.SetStatus(codes.Ok, "")
		}
		return err
	}
}

// InstrumentDefinition returns a shallow copy of def with all step actions and compensations
// wrapped in OpenTelemetry spans.
func InstrumentDefinition(tracer trace.Tracer, def *saga.Definition) *saga.Definition {
	if def == nil {
		return nil
	}
	out := *def
	out.Steps = make([]saga.Step, len(def.Steps))
	for i, st := range def.Steps {
		cp := st
		cp.Action = WrapAction(tracer, st.Name, st.Action)
		cp.Compensate = WrapCompensation(tracer, st.Name, st.Compensate)
		if len(st.Parallel) > 0 {
			cp.Parallel = make([]saga.Step, len(st.Parallel))
			for j, sub := range st.Parallel {
				subCp := sub
				subCp.Action = WrapAction(tracer, sub.Name, sub.Action)
				subCp.Compensate = WrapCompensation(tracer, sub.Name, sub.Compensate)
				cp.Parallel[j] = subCp
			}
		}
		out.Steps[i] = cp
	}
	return &out
}

// MetricsHooks returns saga.Hooks that emit OpenTelemetry counters and step-duration histograms.
func MetricsHooks(meter metric.Meter) (saga.Hooks, error) {
	if meter == nil {
		meter = otel.Meter(instrumentationName)
	}

	sagaStarted, err := meter.Int64Counter("saga.started", metric.WithDescription("Number of sagas started"))
	if err != nil {
		return saga.Hooks{}, err
	}
	sagaCompleted, err := meter.Int64Counter("saga.completed", metric.WithDescription("Number of sagas completed"))
	if err != nil {
		return saga.Hooks{}, err
	}
	sagaFailed, err := meter.Int64Counter("saga.failed", metric.WithDescription("Number of sagas failed"))
	if err != nil {
		return saga.Hooks{}, err
	}
	sagaWaiting, err := meter.Int64Counter("saga.waiting", metric.WithDescription("Number of sagas transitioned to waiting"))
	if err != nil {
		return saga.Hooks{}, err
	}
	sagaCompFinished, err := meter.Int64Counter("saga.compensation.finished", metric.WithDescription("Number of saga compensations finished"))
	if err != nil {
		return saga.Hooks{}, err
	}
	stepStarted, err := meter.Int64Counter("saga.step.started", metric.WithDescription("Number of saga step attempts started"))
	if err != nil {
		return saga.Hooks{}, err
	}
	stepSucceeded, err := meter.Int64Counter("saga.step.succeeded", metric.WithDescription("Number of saga steps succeeded"))
	if err != nil {
		return saga.Hooks{}, err
	}
	stepFailed, err := meter.Int64Counter("saga.step.failed", metric.WithDescription("Number of saga step failures"))
	if err != nil {
		return saga.Hooks{}, err
	}
	stepSkipped, err := meter.Int64Counter("saga.step.skipped", metric.WithDescription("Number of saga steps skipped"))
	if err != nil {
		return saga.Hooks{}, err
	}
	stepCompOK, err := meter.Int64Counter("saga.step.compensation.succeeded", metric.WithDescription("Number of step compensations succeeded"))
	if err != nil {
		return saga.Hooks{}, err
	}
	stepCompKO, err := meter.Int64Counter("saga.step.compensation.failed", metric.WithDescription("Number of step compensations failed"))
	if err != nil {
		return saga.Hooks{}, err
	}
	stepDuration, err := meter.Float64Histogram(
		"saga.step.duration",
		metric.WithDescription("Duration of saga step execution in seconds"),
		metric.WithUnit("s"),
	)
	if err != nil {
		return saga.Hooks{}, err
	}

	sagaAttrs := func(inst *saga.Instance) metric.MeasurementOption {
		return metric.WithAttributes(attribute.String("saga.name", inst.Name))
	}
	stepAttrs := func(inst *saga.Instance, ss saga.StepState) metric.MeasurementOption {
		return metric.WithAttributes(
			attribute.String("saga.name", inst.Name),
			attribute.String("saga.step.name", ss.Name),
		)
	}

	return saga.Hooks{
		OnSagaStarted: func(ctx context.Context, inst *saga.Instance) {
			sagaStarted.Add(ctx, 1, sagaAttrs(inst))
		},
		OnSagaCompleted: func(ctx context.Context, inst *saga.Instance) {
			sagaCompleted.Add(ctx, 1, sagaAttrs(inst))
		},
		OnSagaFailed: func(ctx context.Context, inst *saga.Instance, _ error) {
			sagaFailed.Add(ctx, 1, sagaAttrs(inst))
		},
		OnSagaWaiting: func(ctx context.Context, inst *saga.Instance, _ saga.StepState) {
			sagaWaiting.Add(ctx, 1, sagaAttrs(inst))
		},
		OnSagaCompensatingFinished: func(ctx context.Context, inst *saga.Instance) {
			sagaCompFinished.Add(ctx, 1, metric.WithAttributes(
				attribute.String("saga.name", inst.Name),
				attribute.String("saga.status", string(inst.Status)),
			))
		},
		OnStepStart: func(ctx context.Context, inst *saga.Instance, ss saga.StepState) {
			stepStarted.Add(ctx, 1, stepAttrs(inst, ss))
		},
		OnStepSuccess: func(ctx context.Context, inst *saga.Instance, ss saga.StepState) {
			stepSucceeded.Add(ctx, 1, stepAttrs(inst, ss))
			if !ss.StartedAt.IsZero() && !ss.FinishedAt.IsZero() {
				stepDuration.Record(ctx, ss.FinishedAt.Sub(ss.StartedAt).Seconds(), stepAttrs(inst, ss))
			}
		},
		OnStepFailure: func(ctx context.Context, inst *saga.Instance, ss saga.StepState, _ error) {
			stepFailed.Add(ctx, 1, stepAttrs(inst, ss))
		},
		OnStepSkipped: func(ctx context.Context, inst *saga.Instance, ss saga.StepState) {
			stepSkipped.Add(ctx, 1, stepAttrs(inst, ss))
		},
		OnStepCompensationOK: func(ctx context.Context, inst *saga.Instance, ss saga.StepState) {
			stepCompOK.Add(ctx, 1, stepAttrs(inst, ss))
		},
		OnStepCompensationKO: func(ctx context.Context, inst *saga.Instance, ss saga.StepState, _ error) {
			stepCompKO.Add(ctx, 1, stepAttrs(inst, ss))
		},
	}, nil
}
