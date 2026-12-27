package saga_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
	"github.com/xfrr/go-cqrsify/saga"
)

func TestCoordinator_WaitForSignal_ResumeAndRun(t *testing.T) {
	t.Parallel()

	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	waitingHookCalled := 0
	var approvedBy string
	def := &saga.Definition{
		Name: "approval-flow",
		Steps: []saga.Step{
			{
				Name: "request_approval",
				Action: func(_ context.Context, ex *saga.Execution) error {
					return saga.WaitForSignal("approval:"+ex.SagaID, 10*time.Minute)
				},
			},
			{
				Name: "finalize",
				Action: func(_ context.Context, ex *saga.Execution) error {
					v, ok := saga.GetStepValueAs[string](ex, "request_approval", "approver")
					require.True(t, ok)
					approvedBy = v
					return nil
				},
			},
		},
	}

	coord := saga.NewCoordinator(def, store, locker, saga.CoordinatorConfig{
		Hooks: saga.Hooks{
			OnSagaWaiting: func(_ context.Context, _ *saga.Instance, _ saga.StepState) {
				waitingHookCalled++
			},
		},
	})

	ctx := context.Background()
	id, err := coord.StartAndRun(ctx, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, waitingHookCalled)

	inst, err := coord.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusWaiting, inst.Status)
	require.Equal(t, saga.StatusWaiting, inst.Steps[0].Status)
	require.Equal(t, "approval:"+id, inst.WaitCorrelationKey)
	require.False(t, inst.WaitDeadline.IsZero())

	// Calling Run while still waiting and before deadline is a no-op.
	require.NoError(t, coord.Run(ctx, id))

	// Wrong step name fails with ErrStepNotFound.
	require.ErrorIs(t, coord.Resume(ctx, id, "wrong_step", nil), saga.ErrStepNotFound)

	// ResumeAndRun completes the waiting step and runs step 2.
	require.NoError(t, coord.ResumeAndRun(ctx, id, "request_approval", map[string]any{"approver": "alice"}))
	require.Equal(t, "alice", approvedBy)

	inst, err = coord.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, inst.Status)
	require.Empty(t, inst.WaitCorrelationKey)
	require.True(t, inst.WaitDeadline.IsZero())
}

func TestCoordinator_WaitForSignal_FailStepAndDeadlineTimeout(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	compCount := 0
	def := &saga.Definition{
		Name: "payment-webhook",
		Steps: []saga.Step{
			{
				Name:       "reserve",
				Action:     func(_ context.Context, _ *saga.Execution) error { return nil },
				Compensate: func(_ context.Context, _ *saga.Execution) error { compCount++; return nil },
			},
			{
				Name: "await_webhook",
				Action: func(_ context.Context, _ *saga.Execution) error {
					return saga.WaitForSignal("wh-1", 5*time.Minute)
				},
			},
		},
	}

	coord := saga.NewCoordinator(def, store, locker, saga.CoordinatorConfig{
		TimeProvider: saga.TimeProviderFunc(func() time.Time { return now }),
	})

	ctx := context.Background()

	// Case 1: FailStep triggers compensation
	id1, err := coord.StartAndRun(ctx, nil, nil)
	require.NoError(t, err)
	err = coord.FailStep(ctx, id1, "await_webhook", errors.New("webhook rejected"))
	require.ErrorContains(t, err, "webhook rejected")
	inst1, err := coord.Get(ctx, id1)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompensateSuccess, inst1.Status)
	require.Equal(t, 1, compCount)

	// Case 2: WaitDeadline expires on subsequent Run
	id2, err := coord.StartAndRun(ctx, nil, nil)
	require.NoError(t, err)
	now = now.Add(6 * time.Minute)
	err = coord.Run(ctx, id2)
	require.ErrorIs(t, err, saga.ErrWaitTimeoutExceeded)
	inst2, err := coord.Get(ctx, id2)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompensateSuccess, inst2.Status)
	require.Equal(t, 2, compCount)
}

func TestCoordinator_DeferredRetryReleasesLockAndResumesWhenDue(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	attempts := 0
	def := &saga.Definition{
		Name: "deferred-retry-saga",
		Steps: []saga.Step{
			{
				Name: "flaky-remote",
				RetryOptions: retry.Options{
					MaxAttempts: 3,
					Strategy:    retry.ConstantStrategy{Delay: 30 * time.Second},
					Jitter:      retry.NoJitter{},
				},
				Action: func(_ context.Context, _ *saga.Execution) error {
					attempts++
					if attempts == 1 {
						return errors.New("rate limited")
					}
					return nil
				},
			},
		},
	}

	coord := saga.NewCoordinator(def, store, locker, saga.CoordinatorConfig{
		TimeProvider:        saga.TimeProviderFunc(func() time.Time { return now }),
		DeferRetryThreshold: 5 * time.Second,
	})

	ctx := context.Background()
	id, err := coord.StartAndRun(ctx, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, attempts)

	inst, err := coord.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusWaiting, inst.Status)
	require.Equal(t, now.Add(30*time.Second), inst.NextRetryAt)

	// Before NextRetryAt: Run is a no-op.
	now = now.Add(10 * time.Second)
	require.NoError(t, coord.Run(ctx, id))
	require.Equal(t, 1, attempts)

	// Once NextRetryAt is reached: Run resumes and succeeds.
	now = now.Add(25 * time.Second)
	require.NoError(t, coord.Run(ctx, id))
	require.Equal(t, 2, attempts)

	inst, err = coord.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, inst.Status)
	require.True(t, inst.NextRetryAt.IsZero())
}

func TestCoordinator_ConditionalStepsAndSkippedHook(t *testing.T) {
	t.Parallel()

	skippedNames := []string{}
	compCalled := []string{}

	type orderState struct {
		RequiresShipping bool `json:"requiresShipping"`
		Notified         bool `json:"notified"`
	}

	def, err := saga.NewBuilder[orderState]("digital-order").
		Step("charge", func(_ context.Context, _ *saga.TypedExecution[orderState]) error {
			return nil
		}).
		Compensate(func(_ context.Context, _ *saga.TypedExecution[orderState]) error {
			compCalled = append(compCalled, "charge")
			return nil
		}).
		Step("ship_package", func(_ context.Context, _ *saga.TypedExecution[orderState]) error {
			t.Fatal("ship_package should have been skipped")
			return nil
		}).
		When(func(ex *saga.TypedExecution[orderState]) bool {
			return ex.State.RequiresShipping
		}).
		Compensate(func(_ context.Context, _ *saga.TypedExecution[orderState]) error {
			compCalled = append(compCalled, "ship_package")
			return nil
		}).
		Step("notify", func(_ context.Context, ex *saga.TypedExecution[orderState]) error {
			ex.State.Notified = true
			return nil
		}).
		Build()
	require.NoError(t, err)

	tc := saga.NewTypedCoordinator(def, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{
		Hooks: saga.Hooks{
			OnStepSkipped: func(_ context.Context, _ *saga.Instance, ss saga.StepState) {
				skippedNames = append(skippedNames, ss.Name)
			},
		},
	})

	ctx := context.Background()
	id, err := tc.StartAndRun(ctx, orderState{RequiresShipping: false}, nil)
	require.NoError(t, err)

	inst, st, err := tc.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, inst.Status)
	require.Equal(t, saga.StatusSkipped, inst.Steps[1].Status)
	require.Equal(t, []string{"ship_package"}, skippedNames)
	require.True(t, st.Notified)
	require.Empty(t, compCalled)
}

func TestCoordinator_PivotStepPreventsCompensationAndCancel(t *testing.T) {
	t.Parallel()

	compCalls := 0
	postPivotAttempts := 0
	def := &saga.Definition{
		Name: "pivot-saga",
		Steps: []saga.Step{
			{
				Name:       "reserve",
				Action:     func(_ context.Context, _ *saga.Execution) error { return nil },
				Compensate: func(_ context.Context, _ *saga.Execution) error { compCalls++; return nil },
			},
			{
				Name:   "capture_payment",
				Pivot:  true,
				Action: func(_ context.Context, _ *saga.Execution) error { return nil },
			},
			{
				Name: "send_receipt",
				RetryOptions: retry.Options{
					MaxAttempts: 1,
					Strategy:    retry.ConstantStrategy{Delay: 0},
				},
				Action: func(_ context.Context, _ *saga.Execution) error {
					postPivotAttempts++
					if postPivotAttempts == 1 {
						return errors.New("smtp down")
					}
					return nil
				},
			},
		},
	}

	store := saga.NewInMemoryStore()
	coord := saga.NewCoordinator(def, store, lock.NewInMemoryLocker(), saga.CoordinatorConfig{})
	ctx := context.Background()

	// Step after pivot fails: no compensation runs!
	id, err := coord.StartAndRun(ctx, nil, nil)
	require.ErrorContains(t, err, "smtp down")
	require.Equal(t, 0, compCalls)

	inst, err := coord.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusFailed, inst.Status)

	// Cancel after pivot is forbidden (if status is non-terminal like RUNNING/WAITING)
	inst.Status = saga.StatusRunning
	require.NoError(t, store.Save(ctx, inst))
	require.ErrorIs(t, coord.Cancel(ctx, id), saga.ErrPivotReached)

	// Retry-forward via Run completes the saga without compensating prior steps.
	require.NoError(t, coord.Run(ctx, id))
	inst, err = coord.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, inst.Status)
	require.Equal(t, 0, compCalls)
}

func TestCoordinator_ParallelSteps_SuccessAndFailureCompensation(t *testing.T) {
	t.Parallel()

	// Case 1: Parallel branches succeed concurrently, then a later step fails -> all parallel branches compensate.
	var (
		mu          sync.Mutex
		compensated = map[string]int{}
		failLater   = true
	)

	def := &saga.Definition{
		Name: "parallel-saga",
		Steps: []saga.Step{
			{
				Name: "fan_out",
				Parallel: []saga.Step{
					{
						Name: "reserve_inventory",
						Action: func(_ context.Context, ex *saga.Execution) error {
							ex.Set("inv", "ok")
							return nil
						},
						Compensate: func(_ context.Context, ex *saga.Execution) error {
							mu.Lock()
							defer mu.Unlock()
							require.Equal(t, "ok", ex.StepData["inv"])
							compensated["reserve_inventory"]++
							return nil
						},
					},
					{
						Name: "check_fraud",
						Action: func(_ context.Context, ex *saga.Execution) error {
							ex.Set("score", 99)
							return nil
						},
						Compensate: func(_ context.Context, ex *saga.Execution) error {
							mu.Lock()
							defer mu.Unlock()
							require.Equal(t, 99, ex.StepData["score"])
							compensated["check_fraud"]++
							return nil
						},
					},
				},
			},
			{
				Name: "finalize",
				RetryOptions: retry.Options{
					MaxAttempts: 1,
					Strategy:    retry.ConstantStrategy{Delay: 0},
				},
				Action: func(_ context.Context, _ *saga.Execution) error {
					if failLater {
						return errors.New("finalize failed")
					}
					return nil
				},
			},
		},
	}

	coord := saga.NewCoordinator(def, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{})
	ctx := context.Background()

	id, err := coord.StartAndRun(ctx, nil, nil)
	require.ErrorContains(t, err, "finalize failed")

	inst, err := coord.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompensateSuccess, inst.Status)
	require.Equal(t, 1, compensated["reserve_inventory"])
	require.Equal(t, 1, compensated["check_fraud"])

	// Case 2: One branch fails inside parallel group -> sibling branch is compensated automatically.
	var siblingCompensated atomic.Int32
	def2 := &saga.Definition{
		Name: "parallel-partial-fail",
		Steps: []saga.Step{
			{
				Name: "fan_out",
				Parallel: []saga.Step{
					{
						Name:   "branch_ok",
						Action: func(_ context.Context, _ *saga.Execution) error { return nil },
						Compensate: func(_ context.Context, _ *saga.Execution) error {
							siblingCompensated.Add(1)
							return nil
						},
					},
					{
						Name: "branch_fail",
						RetryOptions: retry.Options{
							MaxAttempts: 1,
							Strategy:    retry.ConstantStrategy{Delay: 0},
						},
						Action: func(_ context.Context, _ *saga.Execution) error {
							return errors.New("branch boom")
						},
					},
				},
			},
		},
	}
	coord2 := saga.NewCoordinator(def2, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{})
	_, err = coord2.StartAndRun(ctx, nil, nil)
	require.ErrorContains(t, err, "branch boom")
	require.Equal(t, int32(1), siblingCompensated.Load())
}
