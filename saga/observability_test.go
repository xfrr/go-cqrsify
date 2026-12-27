package saga_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
	"github.com/xfrr/go-cqrsify/saga"
)

func TestAuditHooks_SlogHooks_AndCombineHooks(t *testing.T) {
	t.Parallel()

	auditLog := saga.NewInMemoryAuditLog()
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var customCalls int
	combined := saga.CombineHooks(
		saga.AuditHooks(auditLog, nil),
		saga.SlogHooks(logger),
		saga.Hooks{
			OnSagaStarted: func(_ context.Context, _ *saga.Instance) {
				customCalls++
			},
		},
	)

	def := &saga.Definition{
		Name: "obs-saga",
		Steps: []saga.Step{
			{
				Name:       "reserve",
				Action:     func(_ context.Context, _ *saga.Execution) error { return nil },
				Compensate: func(_ context.Context, _ *saga.Execution) error { return nil },
			},
			{
				Name:   "optional_step",
				When:   func(_ *saga.Execution) bool { return false },
				Action: func(_ context.Context, _ *saga.Execution) error { return nil },
			},
			{
				Name: "charge",
				RetryOptions: retry.Options{
					MaxAttempts: 1,
					Strategy:    retry.ConstantStrategy{Delay: 0},
				},
				Action: func(_ context.Context, _ *saga.Execution) error {
					return errors.New("gateway error")
				},
			},
		},
	}

	coord := saga.NewCoordinator(def, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{
		Hooks: combined,
	})

	ctx := context.Background()
	// Include a sensitive value in Input to verify SlogHooks NEVER logs Input payloads.
	id, err := coord.StartAndRun(ctx, map[string]any{"secret_token": "SUPER_SECRET_123"}, nil)
	require.ErrorContains(t, err, "gateway error")
	require.Equal(t, 1, customCalls)

	events := auditLog.Events(id)
	require.NotEmpty(t, events)
	require.Len(t, auditLog.All(), len(events))

	gotTypes := make([]saga.EventType, 0, len(events))
	for _, ev := range events {
		gotTypes = append(gotTypes, ev.Type)
	}
	require.Equal(t, []saga.EventType{
		saga.EventSagaStarted,
		saga.EventStepStarted,
		saga.EventStepSucceeded,
		saga.EventStepSkipped,
		saga.EventStepStarted,
		saga.EventStepFailed,
		saga.EventSagaFailed,
		saga.EventSagaCompensating,
		saga.EventStepCompensationSucceeded,
		saga.EventSagaCompensatingFinished,
	}, gotTypes)

	logs := logBuf.String()
	require.Contains(t, logs, `"saga_id":"`+id+`"`)
	require.Contains(t, logs, `"saga_name":"obs-saga"`)
	require.Contains(t, logs, `"step_name":"reserve"`)
	require.NotContains(t, logs, "SUPER_SECRET_123", "sensitive input payload must never be logged")
}
