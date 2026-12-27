package saga_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
	"github.com/xfrr/go-cqrsify/saga"
)

func TestRunner_StartAsyncAndGracefulStop(t *testing.T) {
	t.Parallel()

	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	var executed atomic.Int32
	def := &saga.Definition{
		Name: "async-checkout",
		Steps: []saga.Step{
			{
				Name: "step-1",
				Action: func(_ context.Context, _ *saga.Execution) error {
					executed.Add(1)
					return nil
				},
			},
		},
	}

	coord := saga.NewCoordinator(def, store, locker, saga.CoordinatorConfig{
		LockTTL: time.Second,
	})

	runner, err := saga.NewRunner(coord, saga.RunnerConfig{
		Concurrency:   2,
		SweepInterval: -1, // disable periodic sweep for this test
	})
	require.NoError(t, err)

	ctx := context.Background()
	require.NoError(t, runner.Start(ctx))
	require.ErrorIs(t, runner.Start(ctx), saga.ErrRunnerAlreadyRunning)

	ids := make([]string, 5)
	for i := range ids {
		id, err := runner.StartAsync(ctx, map[string]any{"n": i}, nil)
		require.NoError(t, err)
		ids[i] = id
	}

	// Graceful stop drains all queued sagas.
	stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	require.NoError(t, runner.Stop(stopCtx))

	require.Equal(t, int32(5), executed.Load())
	for _, id := range ids {
		inst, err := coord.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, saga.StatusCompleted, inst.Status)
	}

	// Enqueue after stop returns ErrRunnerNotRunning.
	require.ErrorIs(t, runner.Enqueue(ctx, ids[0]), saga.ErrRunnerNotRunning)
}

func TestRunner_SweepOnceRecoversPendingAndStaleSagas(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	def := &saga.Definition{
		Name: "order-saga",
		Steps: []saga.Step{
			{
				Name:   "reserve",
				Action: func(_ context.Context, _ *saga.Execution) error { return nil },
				Compensate: func(_ context.Context, _ *saga.Execution) error {
					return nil
				},
			},
			{
				Name:   "charge",
				Action: func(_ context.Context, _ *saga.Execution) error { return nil },
			},
		},
	}

	coord := saga.NewCoordinator(def, store, locker, saga.CoordinatorConfig{
		LockTTL:      time.Second,
		TimeProvider: saga.TimeProviderFunc(func() time.Time { return now }),
		RetryFactory: func(_ saga.Step) *retry.Retrier {
			opts := retry.DefaultOptions()
			opts.MaxAttempts = 1
			return retry.New(opts)
		},
	})

	ctx := context.Background()

	// 1. Pending saga (eligible immediately)
	require.NoError(t, store.Create(ctx, &saga.Instance{
		ID:        "pending-1",
		Name:      "order-saga",
		Status:    saga.StatusPending,
		UpdatedAt: now,
		Steps: []saga.StepState{
			{Index: 0, Name: "reserve", Status: saga.StatusPending, Data: map[string]any{}},
			{Index: 1, Name: "charge", Status: saga.StatusPending, Data: map[string]any{}},
		},
	}))

	// 2. Stale RUNNING saga (eligible)
	require.NoError(t, store.Create(ctx, &saga.Instance{
		ID:        "stale-running-1",
		Name:      "order-saga",
		Status:    saga.StatusRunning,
		Current:   1,
		UpdatedAt: now.Add(-2 * time.Minute),
		Steps: []saga.StepState{
			{Index: 0, Name: "reserve", Status: saga.StatusCompleted, Data: map[string]any{}},
			{Index: 1, Name: "charge", Status: saga.StatusPending, Data: map[string]any{}},
		},
	}))

	// 3. Fresh RUNNING saga (NOT stale yet, should NOT be swept)
	require.NoError(t, store.Create(ctx, &saga.Instance{
		ID:        "fresh-running-1",
		Name:      "order-saga",
		Status:    saga.StatusRunning,
		Current:   0,
		UpdatedAt: now.Add(-5 * time.Second),
		Steps: []saga.StepState{
			{Index: 0, Name: "reserve", Status: saga.StatusRunning, Data: map[string]any{}},
			{Index: 1, Name: "charge", Status: saga.StatusPending, Data: map[string]any{}},
		},
	}))

	// 4. Stale FAILED saga with completed compensable step (eligible for compensation recovery)
	require.NoError(t, store.Create(ctx, &saga.Instance{
		ID:        "stale-failed-1",
		Name:      "order-saga",
		Status:    saga.StatusFailed,
		Current:   1,
		UpdatedAt: now.Add(-2 * time.Minute),
		Steps: []saga.StepState{
			{Index: 0, Name: "reserve", Status: saga.StatusCompleted, Data: map[string]any{}},
			{Index: 1, Name: "charge", Status: saga.StatusFailed, Data: map[string]any{}},
		},
	}))

	// 5. Settled CANCELLED saga (no incomplete compensation, should NOT be swept)
	require.NoError(t, store.Create(ctx, &saga.Instance{
		ID:        "settled-cancelled-1",
		Name:      "order-saga",
		Status:    saga.StatusCancelled,
		Current:   1,
		UpdatedAt: now.Add(-2 * time.Minute),
		Steps: []saga.StepState{
			{Index: 0, Name: "reserve", Status: saga.StatusCompensateSuccess, Data: map[string]any{}},
			{Index: 1, Name: "charge", Status: saga.StatusPending, Data: map[string]any{}},
		},
	}))

	runner, err := saga.NewRunner(coord, saga.RunnerConfig{
		Concurrency:   2,
		SweepInterval: -1,
		StaleAfter:    30 * time.Second,
	})
	require.NoError(t, err)
	require.NoError(t, runner.Start(ctx))

	count, err := runner.SweepOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 3, count)

	stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	require.NoError(t, runner.Stop(stopCtx))

	pendingInst, err := store.Load(ctx, "pending-1")
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, pendingInst.Status)

	staleRunInst, err := store.Load(ctx, "stale-running-1")
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, staleRunInst.Status)

	freshRunInst, err := store.Load(ctx, "fresh-running-1")
	require.NoError(t, err)
	require.Equal(t, saga.StatusRunning, freshRunInst.Status)

	staleFailedInst, err := store.Load(ctx, "stale-failed-1")
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompensateSuccess, staleFailedInst.Status)
}

func TestRunner_PeriodicSweeperAndOnErrorCallback(t *testing.T) {
	t.Parallel()

	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	def := &saga.Definition{
		Name: "periodic-saga",
		Steps: []saga.Step{
			{
				Name:   "fail-step",
				Action: func(_ context.Context, _ *saga.Execution) error { return errors.New("boom") },
			},
		},
	}

	coord := saga.NewCoordinator(def, store, locker, saga.CoordinatorConfig{
		RetryFactory: func(_ saga.Step) *retry.Retrier {
			opts := retry.DefaultOptions()
			opts.MaxAttempts = 1
			return retry.New(opts)
		},
	})

	errReported := make(chan string, 1)
	runner, err := saga.NewRunner(coord, saga.RunnerConfig{
		Concurrency:   1,
		SweepInterval: 10 * time.Millisecond,
		StaleAfter:    time.Millisecond,
		OnError: func(_ context.Context, sagaID string, err error) {
			if sagaID != "" && err != nil {
				select {
				case errReported <- sagaID:
				default:
				}
			}
		},
	})
	require.NoError(t, err)

	ctx := context.Background()
	id, err := coord.Start(ctx, nil, nil)
	require.NoError(t, err)

	require.NoError(t, runner.Start(ctx))
	defer func() {
		stopCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		_ = runner.Stop(stopCtx)
	}()

	select {
	case gotID := <-errReported:
		require.Equal(t, id, gotID)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for periodic sweeper to execute saga")
	}
}

func TestRunner_ValidationAndQueryStoreErrors(t *testing.T) {
	t.Parallel()

	_, err := saga.NewRunner(nil, saga.RunnerConfig{})
	require.ErrorIs(t, err, saga.ErrNilCoordinator)

	// Store that does NOT implement QueryStore
	coord := saga.NewCoordinator(
		&saga.Definition{
			Name:  "simple",
			Steps: []saga.Step{{Name: "s1", Action: func(_ context.Context, _ *saga.Execution) error { return nil }}},
		},
		newMemStore(),
		lock.NewInMemoryLocker(),
		saga.CoordinatorConfig{},
	)
	runner, err := saga.NewRunner(coord, saga.RunnerConfig{SweepInterval: -1})
	require.NoError(t, err)
	_, err = runner.SweepOnce(context.Background())
	require.ErrorIs(t, err, saga.ErrQueryStoreNotSupported)
}
