package saga

import (
	"context"
	"log/slog"
)

// SlogHooks returns Hooks that emit structured logs using log/slog.
// Only correlation identifiers and error summaries are logged; sensitive payloads
// (Input, State, StepData, Metadata) are never emitted.
func SlogHooks(logger *slog.Logger) Hooks {
	if logger == nil {
		logger = slog.Default()
	}

	return Hooks{
		OnSagaStarted: func(ctx context.Context, inst *Instance) {
			logger.InfoContext(ctx, "saga started",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.Int("definition_version", inst.DefinitionVersion),
			)
		},
		OnSagaCompleted: func(ctx context.Context, inst *Instance) {
			logger.InfoContext(ctx, "saga completed",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
			)
		},
		OnSagaFailed: func(ctx context.Context, inst *Instance, err error) {
			logger.ErrorContext(ctx, "saga failed",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.Int("step_index", inst.Current),
				slog.Any("error", err),
			)
		},
		OnSagaCompensating: func(ctx context.Context, inst *Instance, from int) {
			logger.WarnContext(ctx, "saga compensating",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.Int("from_step", from),
			)
		},
		OnSagaCompensatingFinished: func(ctx context.Context, inst *Instance) {
			level := slog.LevelInfo
			if inst.Status == StatusCompensateFailed {
				level = slog.LevelError
			}
			logger.Log(ctx, level, "saga compensation finished",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("status", string(inst.Status)),
				slog.String("failure_reason", inst.FailureReason),
			)
		},
		OnStepStart: func(ctx context.Context, inst *Instance, ss StepState) {
			logger.DebugContext(ctx, "saga step started",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("step_name", ss.Name),
				slog.Int("step_index", ss.Index),
				slog.Int("attempt", ss.Attempt),
			)
		},
		OnStepSuccess: func(ctx context.Context, inst *Instance, ss StepState) {
			logger.DebugContext(ctx, "saga step succeeded",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("step_name", ss.Name),
				slog.Int("step_index", ss.Index),
				slog.Int("attempt", ss.Attempt),
			)
		},
		OnStepFailure: func(ctx context.Context, inst *Instance, ss StepState, err error) {
			logger.WarnContext(ctx, "saga step failed",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("step_name", ss.Name),
				slog.Int("step_index", ss.Index),
				slog.Int("attempt", ss.Attempt),
				slog.Any("error", err),
			)
		},
		OnStepSkipped: func(ctx context.Context, inst *Instance, ss StepState) {
			logger.DebugContext(ctx, "saga step skipped",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("step_name", ss.Name),
				slog.Int("step_index", ss.Index),
			)
		},
		OnSagaWaiting: func(ctx context.Context, inst *Instance, ss StepState) {
			logger.InfoContext(ctx, "saga waiting",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("step_name", ss.Name),
				slog.Int("step_index", ss.Index),
			)
		},
		OnStepCompensationOK: func(ctx context.Context, inst *Instance, ss StepState) {
			logger.InfoContext(ctx, "saga step compensated",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("step_name", ss.Name),
				slog.Int("step_index", ss.Index),
				slog.Int("compensation_attempt", ss.CompensationAttempt),
			)
		},
		OnStepCompensationKO: func(ctx context.Context, inst *Instance, ss StepState, err error) {
			logger.ErrorContext(ctx, "saga step compensation failed",
				slog.String("saga_id", inst.ID),
				slog.String("saga_name", inst.Name),
				slog.String("step_name", ss.Name),
				slog.Int("step_index", ss.Index),
				slog.Int("compensation_attempt", ss.CompensationAttempt),
				slog.Any("error", err),
			)
		},
	}
}
