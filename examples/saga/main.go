package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
	"github.com/xfrr/go-cqrsify/saga"
)

// CheckoutState is the strongly-typed shared state persisted across saga steps.
type CheckoutState struct {
	OrderID           string `json:"orderId"`
	AmountCents       int64  `json:"amountCents"`
	RequiresShipping  bool   `json:"requiresShipping"`
	ReservationID     string `json:"reservationId,omitempty"`
	PaymentID         string `json:"paymentId,omitempty"`
	InventoryReleased bool   `json:"inventoryReleased,omitempty"`
}

func main() {
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	fmt.Println("=== Scenario 1: Typed Saga + Async WaitForSignal + Conditional Step + Pivot + Runner ===")
	runHappyPathWithAsyncSignal(ctx, logger)

	fmt.Println("\n=== Scenario 2: Failure + Failed Compensation + Manual RetryCompensation ===")
	runFailureAndManualCompensationRetry(ctx, logger)
}

func runHappyPathWithAsyncSignal(ctx context.Context, logger *slog.Logger) {
	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()
	auditLog := saga.NewInMemoryAuditLog()

	def, err := saga.NewBuilder[CheckoutState]("checkout").
		Version(1).
		Step("reserve_inventory", func(_ context.Context, ex *saga.TypedExecution[CheckoutState]) error {
			ex.State.ReservationID = "res-" + ex.State.OrderID
			return nil
		}).
		Compensate(func(_ context.Context, ex *saga.TypedExecution[CheckoutState]) error {
			ex.State.InventoryReleased = true
			return nil
		}).
		IdempotencyKey(func(ex *saga.TypedExecution[CheckoutState]) string {
			return "reserve:" + ex.State.OrderID
		}).
		Step("await_fraud_review", func(_ context.Context, ex *saga.TypedExecution[CheckoutState]) error {
			// Pause saga and release lock until an external webhook/reviewer calls Resume.
			return saga.WaitForSignal("fraud:"+ex.State.OrderID, 5*time.Minute)
		}).
		Step("charge_payment", func(_ context.Context, ex *saga.TypedExecution[CheckoutState]) error {
			ex.State.PaymentID = "pay-" + ex.State.OrderID
			return nil
		}).
		Pivot(). // Point of no return: failures after payment capture will not compensate.
		Step("ship_package", func(_ context.Context, _ *saga.TypedExecution[CheckoutState]) error {
			return nil
		}).
		When(func(ex *saga.TypedExecution[CheckoutState]) bool {
			return ex.State.RequiresShipping
		}).
		Build()
	if err != nil {
		panic(err)
	}

	tc := saga.NewTypedCoordinator(def, store, locker, saga.CoordinatorConfig{
		LockTTL: 5 * time.Second,
		Hooks: saga.CombineHooks(
			saga.AuditHooks(auditLog, nil),
			saga.SlogHooks(logger),
		),
	})

	runner, err := saga.NewRunner(tc.Coordinator(), saga.RunnerConfig{
		Concurrency:   2,
		SweepInterval: -1, // manual enqueue / sweep for deterministic demo
	})
	if err != nil {
		panic(err)
	}
	if err := runner.Start(ctx); err != nil {
		panic(err)
	}

	// Start a digital order (RequiresShipping=false -> ship_package will be skipped).
	id, err := tc.Start(ctx, CheckoutState{
		OrderID:          "ord-1001",
		AmountCents:      4999,
		RequiresShipping: false,
	}, map[string]string{"tenant": "acme"})
	if err != nil {
		panic(err)
	}

	// Execute until it suspends on await_fraud_review.
	if err := tc.Run(ctx, id); err != nil {
		panic(err)
	}

	inst, _, _ := tc.Get(ctx, id)
	fmt.Printf("Saga paused in status=%s (correlation_key=%s)\n", inst.Status, inst.WaitCorrelationKey)

	// External fraud service approves the order -> resume and enqueue on the async Runner.
	if err := tc.Resume(ctx, id, "await_fraud_review", map[string]any{"approved_by": "fraud-engine"}); err != nil {
		panic(err)
	}
	if err := runner.Enqueue(ctx, id); err != nil {
		panic(err)
	}

	// Graceful stop drains all queued sagas before returning.
	stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := runner.Stop(stopCtx); err != nil {
		panic(err)
	}

	inst, finalState, err := tc.Get(ctx, id)
	if err != nil {
		panic(err)
	}
	fmt.Printf("Final status=%s state=%+v\n", inst.Status, finalState)
	fmt.Println("Audit timeline:")
	for _, ev := range auditLog.Events(id) {
		fmt.Printf("  - %-28s step=%-20s status=%s\n", ev.Type, ev.StepName, ev.SagaStatus)
	}
}

func runFailureAndManualCompensationRetry(ctx context.Context, logger *slog.Logger) {
	store := saga.NewInMemoryStore()
	locker := lock.NewInMemoryLocker()

	var compAttempts atomic.Int32
	def, err := saga.NewBuilder[CheckoutState]("checkout").
		Version(1).
		Step("reserve_inventory", func(_ context.Context, ex *saga.TypedExecution[CheckoutState]) error {
			ex.State.ReservationID = "res-" + ex.State.OrderID
			return nil
		}).
		Compensate(func(_ context.Context, ex *saga.TypedExecution[CheckoutState]) error {
			if compAttempts.Add(1) == 1 {
				return errors.New("inventory service temporarily unreachable")
			}
			ex.State.InventoryReleased = true
			return nil
		}).
		CompensationRetry(retry.Options{
			MaxAttempts: 1,
			Strategy:    retry.ConstantStrategy{Delay: 0},
		}).
		Step("charge_payment", func(_ context.Context, _ *saga.TypedExecution[CheckoutState]) error {
			return errors.New("card declined")
		}).
		Retry(retry.Options{
			MaxAttempts: 1,
			Strategy:    retry.ConstantStrategy{Delay: 0},
		}).
		Build()
	if err != nil {
		panic(err)
	}

	tc := saga.NewTypedCoordinator(def, store, locker, saga.CoordinatorConfig{
		Hooks: saga.SlogHooks(logger),
	})

	id, err := tc.StartAndRun(ctx, CheckoutState{OrderID: "ord-2002", AmountCents: 1999}, nil)
	fmt.Printf("Initial run error: %v\n", err)

	inst, state, _ := tc.Get(ctx, id)
	fmt.Printf("After failure: status=%s inventory_released=%v\n", inst.Status, state.InventoryReleased)

	// Operator retries the failed compensation once the inventory service recovers.
	if err := tc.RetryCompensation(ctx, id); err != nil {
		panic(err)
	}

	inst, state, _ = tc.Get(ctx, id)
	fmt.Printf("After RetryCompensation: status=%s inventory_released=%v\n", inst.Status, state.InventoryReleased)
}
