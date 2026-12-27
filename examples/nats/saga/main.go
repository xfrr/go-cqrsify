package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/xfrr/go-cqrsify/messaging"
	messagingnats "github.com/xfrr/go-cqrsify/messaging/nats"
	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
	"github.com/xfrr/go-cqrsify/saga"
)

const streamName = "cqrsify_examples_sagas"

var (
	orderSubjects = saga.RemoteSubjects{
		Action:     "cqrsify.examples.sagas.order.reserve.cmd",
		Compensate: "cqrsify.examples.sagas.order.reserve.compensate.cmd",
		Timeout:    5 * time.Second,
	}
	paymentSubjects = saga.RemoteSubjects{
		Action:     "cqrsify.examples.sagas.payment.charge.cmd",
		Compensate: "cqrsify.examples.sagas.payment.refund.cmd",
		Timeout:    10 * time.Second,
	}
	inventorySubjects = saga.RemoteSubjects{
		Action:     "cqrsify.examples.sagas.inventory.reduce.cmd",
		Compensate: "cqrsify.examples.sagas.inventory.restore.cmd",
		Timeout:    5 * time.Second,
	}
	deliverySubjects = saga.RemoteSubjects{
		Action:     "cqrsify.examples.sagas.delivery.ship.cmd",
		Compensate: "cqrsify.examples.sagas.delivery.cancel.cmd",
		Timeout:    5 * time.Second,
	}
	allSubjects = []saga.RemoteSubjects{
		orderSubjects,
		paymentSubjects,
		inventorySubjects,
		deliverySubjects,
	}
)

func main() {
	ctx, signalCancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer signalCancel()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(ctx, logger); err != nil {
		logger.Error("nats saga example failed", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	nc, err := nats.Connect(nats.DefaultURL)
	if err != nil {
		return fmt.Errorf("connect nats: %w", err)
	}
	defer func() {
		_ = nc.Drain()
		nc.Close()
	}()

	js, err := jetstream.New(nc)
	if err != nil {
		return fmt.Errorf("init jetstream: %w", err)
	}

	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:      streamName,
		Subjects:  []string{"cqrsify.examples.sagas.>"},
		Storage:   jetstream.MemoryStorage,
		Retention: jetstream.LimitsPolicy,
	}); err != nil {
		return fmt.Errorf("create stream: %w", err)
	}
	defer func() {
		// Use a non-cancelled context so cleanup succeeds even on SIGINT/SIGTERM.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = js.DeleteStream(cleanupCtx, streamName)
	}()

	jsonSerializer := messaging.NewJSONSerializer()
	jsonDeserializer := messaging.NewJSONDeserializer()
	// Registers .cmd, .result, and .error codecs for every action and compensation subject.
	saga.RegisterRemoteSubjects(jsonSerializer, jsonDeserializer, allSubjects...)

	publisher, err := messagingnats.NewJetStreamMessagePublisher(
		js,
		streamName,
		messagingnats.WithJetStreamPublishMessageSerializer(jsonSerializer),
		messagingnats.WithJetStreamPublishMessageDeserializer(jsonDeserializer),
	)
	if err != nil {
		return fmt.Errorf("create publisher: %w", err)
	}

	filterSubjects := make([]string, 0, len(allSubjects)*2)
	for _, s := range allSubjects {
		filterSubjects = append(filterSubjects, s.Action, s.Compensate)
	}

	cmdConsumer, err := messagingnats.NewJetStreamMessageConsumer(
		ctx,
		js,
		streamName,
		messagingnats.WithJetStreamConsumerMessageSerializer[jetstream.ConsumerConfig](jsonSerializer),
		messagingnats.WithJetStreamConsumerMessageDeserializer[jetstream.ConsumerConfig](jsonDeserializer),
		messagingnats.WithJetStreamConsumerConfig(jetstream.ConsumerConfig{
			Name:           "cqrsify_examples_sagas_consumer",
			AckPolicy:      jetstream.AckExplicitPolicy,
			FilterSubjects: filterSubjects,
		}),
	)
	if err != nil {
		return fmt.Errorf("create consumer: %w", err)
	}

	unsub, err := cmdConsumer.SubscribeWithReply(ctx, newCommandRoutedHandler())
	if err != nil {
		return fmt.Errorf("subscribe command router: %w", err)
	}
	defer func() { _ = unsub() }()

	cmdBus := messagingnats.NewJetStreamCommandBus(publisher, cmdConsumer)
	def, err := buildCheckoutDefinition(cmdBus)
	if err != nil {
		return fmt.Errorf("build saga definition: %w", err)
	}

	auditLog := saga.NewInMemoryAuditLog()
	coord := saga.NewCoordinator(def, saga.NewInMemoryStore(), lock.NewInMemoryLocker(), saga.CoordinatorConfig{
		LockTTL: 10 * time.Second,
		Hooks: saga.CombineHooks(
			saga.SlogHooks(logger),
			saga.AuditHooks(auditLog, nil),
		),
	})

	runner, err := saga.NewRunner(coord, saga.RunnerConfig{
		Concurrency:   2,
		SweepInterval: time.Second,
		OnError: func(errCtx context.Context, sagaID string, runErr error) {
			logger.ErrorContext(errCtx, "saga execution error",
				slog.String("saga_id", sagaID),
				slog.Any("error", runErr),
			)
		},
	})
	if err != nil {
		return fmt.Errorf("create runner: %w", err)
	}
	if err := runner.Start(ctx); err != nil {
		return fmt.Errorf("start runner: %w", err)
	}

	input := map[string]any{
		"user_id":          "u-42",
		"sku":              "SKU-RED-42",
		"qty":              2,
		"amount":           int64(2599),
		"currency":         "EUR",
		"shipping_address": "Av. Principal 123",
	}

	id, err := runner.StartAsync(ctx, input, map[string]string{"tenant": "acme"})
	if err != nil {
		return fmt.Errorf("start saga: %w", err)
	}

	// Graceful stop drains queued sagas and waits for completion.
	stopCtx, stopCancel := context.WithTimeout(ctx, 30*time.Second)
	defer stopCancel()
	if err := runner.Stop(stopCtx); err != nil {
		return fmt.Errorf("stop runner: %w", err)
	}

	inst, err := coord.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("load saga state: %w", err)
	}
	fmt.Printf("Saga %s finished with status=%s\n", inst.ID, inst.Status)
	fmt.Println("Audit timeline:")
	for _, ev := range auditLog.Events(id) {
		fmt.Printf("  - %-28s step=%-18s status=%s\n", ev.Type, ev.StepName, ev.SagaStatus)
	}
	return nil
}

func buildCheckoutDefinition(cmdBus messaging.CommandBusReplier) (*saga.Definition, error) {
	return saga.NewDefinitionBuilder("checkout").
		Version(1).
		Step(saga.Step{
			Name:                     "create_order",
			Action:                   saga.MessagingRemoteAction(cmdBus, orderSubjects),
			Compensate:               saga.MessagingRemoteCompensation(cmdBus, orderSubjects),
			RetryOptions:             retry.Options{MaxAttempts: 5, Strategy: retry.ExponentialStrategy{Base: 500 * time.Millisecond, Factor: 2.0, Cap: 5 * time.Second}},
			CompensationRetryOptions: retry.Options{MaxAttempts: 3, Strategy: retry.ExponentialStrategy{Base: 500 * time.Millisecond, Factor: 2.0, Cap: 5 * time.Second}},
			Timeout:                  orderSubjects.Timeout,
			IdempotencyFn:            func(ex *saga.Execution) string { return "order:" + ex.SagaID },
		}).
		Step(saga.Step{
			Name:                     "process_payment",
			Action:                   saga.MessagingRemoteAction(cmdBus, paymentSubjects),
			Compensate:               saga.MessagingRemoteCompensation(cmdBus, paymentSubjects),
			RetryOptions:             retry.Options{MaxAttempts: 3, Strategy: retry.ExponentialStrategy{Base: time.Second, Factor: 2.0, Cap: 8 * time.Second}},
			CompensationRetryOptions: retry.Options{MaxAttempts: 2, Strategy: retry.ExponentialStrategy{Base: 2 * time.Second, Factor: 2.0, Cap: 10 * time.Second}},
			Timeout:                  paymentSubjects.Timeout,
			IdempotencyFn:            func(ex *saga.Execution) string { return "payment:" + ex.SagaID },
		}).
		Step(saga.Step{
			Name:                     "update_inventory",
			Action:                   saga.MessagingRemoteAction(cmdBus, inventorySubjects),
			Compensate:               saga.MessagingRemoteCompensation(cmdBus, inventorySubjects),
			RetryOptions:             retry.Options{MaxAttempts: 4, Strategy: retry.ExponentialStrategy{Base: 400 * time.Millisecond, Factor: 2.0, Cap: 6 * time.Second}},
			CompensationRetryOptions: retry.Options{MaxAttempts: 3, Strategy: retry.ExponentialStrategy{Base: 500 * time.Millisecond, Factor: 2.0, Cap: 5 * time.Second}},
			Timeout:                  inventorySubjects.Timeout,
			IdempotencyFn:            func(ex *saga.Execution) string { return "inventory:" + ex.SagaID },
		}).
		Step(saga.Step{
			Name:                     "deliver_order",
			Action:                   saga.MessagingRemoteAction(cmdBus, deliverySubjects),
			Compensate:               saga.MessagingRemoteCompensation(cmdBus, deliverySubjects),
			RetryOptions:             retry.Options{MaxAttempts: 2, Strategy: retry.ExponentialStrategy{Base: time.Second, Factor: 2.0, Cap: 5 * time.Second}},
			CompensationRetryOptions: retry.Options{MaxAttempts: 3, Strategy: retry.ExponentialStrategy{Base: 500 * time.Millisecond, Factor: 2.0, Cap: 5 * time.Second}},
			Timeout:                  deliverySubjects.Timeout,
			IdempotencyFn:            func(ex *saga.Execution) string { return "delivery:" + ex.SagaID },
		}).
		Build()
}

func newCommandRoutedHandler() *messaging.CommandHandlerWithReplyTypedRouter {
	cmdRouter := messaging.NewCommandHandlerWithReplyTypedRouter()
	cmdRouter.Register(
		orderSubjects.Action,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"order_id": "order-12345"}), nil
		}),
	)
	cmdRouter.Register(
		orderSubjects.Compensate,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"compensated": true}), nil
		}),
	)
	cmdRouter.Register(
		paymentSubjects.Action,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"payment_id": "payment-67890"}), nil
		}),
	)
	cmdRouter.Register(
		paymentSubjects.Compensate,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"refunded": true}), nil
		}),
	)
	cmdRouter.Register(
		inventorySubjects.Action,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"inventory_updated": true}), nil
		}),
	)
	cmdRouter.Register(
		inventorySubjects.Compensate,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"inventory_restored": true}), nil
		}),
	)
	cmdRouter.Register(
		deliverySubjects.Action,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"shipment_id": "shipment-54321"}), nil
		}),
	)
	cmdRouter.Register(
		deliverySubjects.Compensate,
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, cmd saga.RemotePayload) (messaging.CommandReply, error) {
			return saga.RemoteResultOK(cmd, map[string]any{"delivery_canceled": true}), nil
		}),
	)
	return cmdRouter
}
