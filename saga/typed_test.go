package saga_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
	"github.com/xfrr/go-cqrsify/saga"
)

type checkoutState struct {
	OrderID           string `json:"orderId"`
	AmountCents       int64  `json:"amountCents"`
	ReservationID     string `json:"reservationId,omitempty"`
	PaymentID         string `json:"paymentId,omitempty"`
	InventoryReleased bool   `json:"inventoryReleased,omitempty"`
}

func TestTypedCoordinator_SuccessPreservesExactTypes(t *testing.T) {
	t.Parallel()

	def, err := saga.NewBuilder[checkoutState]("checkout").
		Version(1).
		Step("reserve_inventory", func(_ context.Context, ex *saga.TypedExecution[checkoutState]) error {
			ex.State.ReservationID = "res-" + ex.State.OrderID
			ex.Set("warehouse", "eu-west-1")
			return nil
		}).
		Timeout(5 * time.Second).
		IdempotencyKey(func(ex *saga.TypedExecution[checkoutState]) string {
			return "reserve:" + ex.State.OrderID
		}).
		Step("charge_payment", func(_ context.Context, ex *saga.TypedExecution[checkoutState]) error {
			// Verify previous step's typed state and step output are both accessible.
			require.Equal(t, "res-ord-99", ex.State.ReservationID)
			wh, ok := saga.GetStepValueAs[string](ex.Execution, "reserve_inventory", "warehouse")
			require.True(t, ok)
			require.Equal(t, "eu-west-1", wh)

			ex.State.PaymentID = "pay-777"
			return nil
		}).
		Build()
	require.NoError(t, err)
	require.Equal(t, "checkout", def.Name())
	require.Equal(t, 1, def.Version())

	tc := saga.NewTypedCoordinator(def, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{
		LockTTL: time.Second,
	})

	ctx := context.Background()
	id, err := tc.StartAndRun(ctx, checkoutState{
		OrderID:     "ord-99",
		AmountCents: 2599,
	}, map[string]string{"tenant": "acme"})
	require.NoError(t, err)

	inst, finalState, err := tc.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, inst.Status)
	require.Equal(t, 1, inst.DefinitionVersion)
	require.Equal(t, int64(2599), finalState.AmountCents)
	require.Equal(t, "res-ord-99", finalState.ReservationID)
	require.Equal(t, "pay-777", finalState.PaymentID)
	require.Equal(t, "reserve:ord-99", inst.Steps[0].LastIdempotencyKey)
}

func TestTypedCoordinator_FailureCompensatesAndPersistsState(t *testing.T) {
	t.Parallel()

	def, err := saga.NewBuilder[checkoutState]("checkout").
		Version(1).
		Step("reserve_inventory", func(_ context.Context, ex *saga.TypedExecution[checkoutState]) error {
			ex.State.ReservationID = "res-1"
			return nil
		}).
		Compensate(func(_ context.Context, ex *saga.TypedExecution[checkoutState]) error {
			require.Equal(t, "res-1", ex.State.ReservationID)
			ex.State.InventoryReleased = true
			return nil
		}).
		CompensationTimeout(2 * time.Second).
		CompensationIdempotencyKey(func(ex *saga.TypedExecution[checkoutState]) string {
			return "release:" + ex.State.OrderID
		}).
		Step("charge_payment", func(_ context.Context, _ *saga.TypedExecution[checkoutState]) error {
			return errors.New("card declined")
		}).
		Retry(retry.Options{MaxAttempts: 1, Strategy: retry.ConstantStrategy{Delay: 0}}).
		Build()
	require.NoError(t, err)

	tc := saga.NewTypedCoordinator(def, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{})
	ctx := context.Background()

	id, err := tc.StartAndRun(ctx, checkoutState{OrderID: "ord-1", AmountCents: 500}, nil)
	require.ErrorContains(t, err, "card declined")

	inst, state, err := tc.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompensateSuccess, inst.Status)
	require.True(t, state.InventoryReleased)
}

func TestRegistry_VersioningAndMismatchProtection(t *testing.T) {
	t.Parallel()

	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	defV1, err := saga.NewDefinitionBuilder("order-flow").
		Version(1).
		Step(saga.Step{
			Name:   "s1",
			Action: func(_ context.Context, ex *saga.Execution) error { ex.Set("v", 1); return nil },
		}).
		Build()
	require.NoError(t, err)

	defV2, err := saga.NewDefinitionBuilder("order-flow").
		Version(2).
		Step(saga.Step{
			Name:   "s1",
			Action: func(_ context.Context, ex *saga.Execution) error { ex.Set("v", 2); return nil },
		}).
		Step(saga.Step{
			Name:   "s2",
			Action: func(_ context.Context, _ *saga.Execution) error { return nil },
		}).
		Build()
	require.NoError(t, err)

	reg := saga.NewRegistry()
	require.NoError(t, reg.Register(defV1))
	require.ErrorIs(t, reg.Register(defV1), saga.ErrDefinitionAlreadyRegistered)
	require.NoError(t, reg.Register(defV2))

	latest, ok := reg.Latest("order-flow")
	require.True(t, ok)
	require.Equal(t, 2, latest.Version)

	ctx := context.Background()
	// Start instance with v1
	c1 := saga.NewCoordinator(defV1, store, locker, saga.CoordinatorConfig{})
	id, err := c1.Start(ctx, map[string]any{"orderId": "o-1"}, nil)
	require.NoError(t, err)

	// Attempting to run v1 instance with v2 coordinator directly fails with ErrDefinitionVersionMismatch.
	c2 := saga.NewCoordinator(defV2, store, locker, saga.CoordinatorConfig{})
	require.ErrorIs(t, c2.Run(ctx, id), saga.ErrDefinitionVersionMismatch)

	// Registry resolves the exact v1 coordinator and completes the saga safely.
	inst, err := store.Load(ctx, id)
	require.NoError(t, err)

	resolvedCoord, err := reg.CoordinatorFor(inst, store, locker, saga.CoordinatorConfig{})
	require.NoError(t, err)
	require.NoError(t, resolvedCoord.Run(ctx, id))

	finalInst, err := store.Load(ctx, id)
	require.NoError(t, err)
	require.Equal(t, saga.StatusCompleted, finalInst.Status)
	require.Equal(t, 1, finalInst.Steps[0].Data["v"])
}

func TestExecutionTypedHelpers(t *testing.T) {
	t.Parallel()

	ex := &saga.Execution{
		SagaID: "s-1",
		Instance: &saga.Instance{
			Input: map[string]any{"count": 42},
			Steps: []saga.StepState{
				{Name: "step-a", Data: map[string]any{"token": "abc"}},
			},
		},
		StepData: map[string]any{"flag": true},
	}

	flag, ok := saga.GetAs[bool](ex, "flag")
	require.True(t, ok)
	require.True(t, flag)

	count, ok := saga.GetInputAs[int](ex, "count")
	require.True(t, ok)
	require.Equal(t, 42, count)

	tok, ok := saga.GetStepValueAs[string](ex, "step-a", "token")
	require.True(t, ok)
	require.Equal(t, "abc", tok)

	_, ok = saga.GetStepValueAs[int](ex, "step-a", "token")
	require.False(t, ok)
}
