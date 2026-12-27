package saga_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
	messagingmock "github.com/xfrr/go-cqrsify/messaging/mock"
	"github.com/xfrr/go-cqrsify/saga"
)

func newRemoteStepTestExecution() *saga.Execution {
	return &saga.Execution{
		SagaID: "saga-123",
		Def: &saga.Definition{
			Steps: []saga.Step{
				{
					Name: "reserve-inventory",
					IdempotencyFn: func(ex *saga.Execution) string {
						return "inv:" + ex.SagaID
					},
				},
			},
		},
		Instance: &saga.Instance{
			Input:    map[string]any{"orderId": "o-1"},
			Metadata: map[string]string{"traceId": "t-1"},
			Steps:    []saga.StepState{{Attempt: 2, CompensationAttempt: 3}},
		},
		StepIndex: 0,
		StepData:  map[string]any{},
	}
}

func TestMessagingRemoteAction_SuccessMergesOutputs(t *testing.T) {
	t.Parallel()

	ex := newRemoteStepTestExecution()
	var captured saga.RemotePayload
	bus := &messagingmock.CommandBusReplier{
		PublishRequestFunc: func(_ context.Context, cmd messaging.Command) (messaging.Message, error) {
			rp, ok := cmd.(saga.RemotePayload)
			require.True(t, ok)
			captured = rp
			return saga.RemoteResultOK(rp, map[string]any{"reservationId": "res-42"}), nil
		},
	}

	action := saga.MessagingRemoteAction(bus, saga.RemoteSubjects{Action: "inventory.reserve.cmd"})
	require.NoError(t, action(context.Background(), ex))

	require.Equal(t, "saga-123", captured.SagaID)
	require.Equal(t, "reserve-inventory", captured.Step)
	require.Equal(t, "ACTION", captured.Type)
	require.Equal(t, 2, captured.Attempt)
	require.Equal(t, "inv:saga-123", captured.IdempotencyKey)

	val, ok := ex.Get("reservationId")
	require.True(t, ok)
	require.Equal(t, "res-42", val)
}

func TestMessagingRemoteAction_ReturnsContextualErrorWhenRemoteReplyIsNotOK(t *testing.T) {
	t.Parallel()

	ex := newRemoteStepTestExecution()
	bus := &messagingmock.CommandBusReplier{
		PublishRequestFunc: func(_ context.Context, _ messaging.Command) (messaging.Message, error) {
			return saga.RemoteResult{RemoteResultData: saga.RemoteResultData{OK: false, Error: "insufficient funds"}}, nil
		},
		SubscribeWithReplyFunc: func(_ context.Context, _ messaging.MessageHandlerWithReply[messaging.Command, messaging.CommandReply]) (messaging.UnsubscribeFunc, error) {
			return nil, nil
		},
	}

	action := saga.MessagingRemoteAction(bus, saga.RemoteSubjects{Action: "inventory.reserve.cmd"})
	err := action(context.Background(), ex)
	require.Error(t, err)

	stepErr, ok := saga.AsStepResponseError(err)
	require.True(t, ok)
	require.Equal(t, "saga-123", stepErr.SagaID)
	require.Equal(t, "reserve-inventory", stepErr.StepName)
	require.Equal(t, "ACTION", stepErr.StepType)
	require.Equal(t, "insufficient funds", stepErr.Reason)

	require.ErrorContains(t, err, "remote ACTION failed")
	require.ErrorContains(t, err, "saga_id=saga-123")
	require.ErrorContains(t, err, "step=reserve-inventory")
	require.ErrorContains(t, err, "insufficient funds")
}

func TestMessagingRemoteCompensation_UsesCompensationAttemptAndDistinctIdempotencyKey(t *testing.T) {
	t.Parallel()

	ex := newRemoteStepTestExecution()
	var captured saga.RemotePayload
	bus := &messagingmock.CommandBusReplier{
		PublishRequestFunc: func(_ context.Context, cmd messaging.Command) (messaging.Message, error) {
			rp, ok := cmd.(saga.RemotePayload)
			require.True(t, ok)
			captured = rp
			return saga.RemoteResultOK(rp, nil), nil
		},
	}

	compensate := saga.MessagingRemoteCompensation(bus, saga.RemoteSubjects{Compensate: "inventory.reserve.compensate.cmd"})
	require.NoError(t, compensate(context.Background(), ex))

	require.Equal(t, "COMPENSATE", captured.Type)
	require.Equal(t, 3, captured.Attempt)
	require.Equal(t, "inv:saga-123:compensate", captured.IdempotencyKey)

	// Custom CompensationIdempotencyFn takes precedence
	ex.Def.Steps[0].CompensationIdempotencyFn = func(e *saga.Execution) string {
		return "custom-comp:" + e.SagaID
	}
	require.NoError(t, compensate(context.Background(), ex))
	require.Equal(t, "custom-comp:saga-123", captured.IdempotencyKey)
}

func TestMessagingRemoteCompensation_ReturnsContextualErrorWhenRemoteErrorIsEmpty(t *testing.T) {
	t.Parallel()

	ex := newRemoteStepTestExecution()
	bus := &messagingmock.CommandBusReplier{
		PublishRequestFunc: func(_ context.Context, _ messaging.Command) (messaging.Message, error) {
			return saga.RemoteResult{RemoteResultData: saga.RemoteResultData{OK: false, Error: "   "}}, nil
		},
		SubscribeWithReplyFunc: func(_ context.Context, _ messaging.MessageHandlerWithReply[messaging.Command, messaging.CommandReply]) (messaging.UnsubscribeFunc, error) {
			return nil, nil
		},
	}

	compensate := saga.MessagingRemoteCompensation(bus, saga.RemoteSubjects{Compensate: "inventory.reserve.compensate.cmd"})
	err := compensate(context.Background(), ex)
	require.Error(t, err)

	var stepErr saga.StepResponseError
	require.True(t, errors.As(err, &stepErr))
	require.Equal(t, "saga-123", stepErr.SagaID)
	require.Equal(t, "reserve-inventory", stepErr.StepName)
	require.Equal(t, "COMPENSATE", stepErr.StepType)
	require.Equal(t, "remote replied with ok=false and empty error", stepErr.Reason)

	require.ErrorContains(t, err, "remote COMPENSATE failed")
	require.ErrorContains(t, err, "saga_id=saga-123")
	require.ErrorContains(t, err, "step=reserve-inventory")
	require.ErrorContains(t, err, "remote replied with ok=false and empty error")
}

func TestRemoteStepJSONCodecsAndHelpers(t *testing.T) {
	t.Parallel()

	payload := saga.RemotePayload{
		BaseCommand: messaging.NewBaseCommand("order.reserve.cmd"),
		RemotePayloadData: saga.RemotePayloadData{
			SagaID:         "saga-1",
			Step:           "reserve",
			Type:           "ACTION",
			Attempt:        1,
			IdempotencyKey: "k-1",
			Input:          map[string]any{"sku": "ABC"},
			StepData:       map[string]any{"qty": 2},
			Metadata:       map[string]string{"tenant": "acme"},
		},
	}

	encodedPayload := saga.RemotePayloadFromJSONEncoder(payload)
	decodedPayloadMsg, err := saga.RemotePayloadFromJSONDecoder(encodedPayload)
	require.NoError(t, err)
	decodedPayload, ok := decodedPayloadMsg.(saga.RemotePayload)
	require.True(t, ok)
	require.Equal(t, payload.SagaID, decodedPayload.SagaID)
	require.Equal(t, payload.Step, decodedPayload.Step)
	require.Equal(t, payload.IdempotencyKey, decodedPayload.IdempotencyKey)

	errResult := saga.RemoteResultError(payload, "out of stock")
	require.False(t, errResult.OK)
	require.Equal(t, "out of stock", errResult.Error)
	require.Equal(t, "order.reserve.cmd.error", errResult.MessageType())

	encodedResult := saga.RemoteResultFromJSONEncoder(errResult)
	decodedResultMsg, err := saga.RemoteResultFromJSONDecoder(encodedResult)
	require.NoError(t, err)
	decodedResult, ok := decodedResultMsg.(saga.RemoteResult)
	require.True(t, ok)
	require.Equal(t, errResult.SagaID, decodedResult.SagaID)
	require.Equal(t, errResult.Error, decodedResult.Error)
	require.False(t, decodedResult.OK)
}

func TestRegisterRemoteSubjects_RoundTripAllMessageTypes(t *testing.T) {
	t.Parallel()

	ser := messaging.NewJSONSerializer()
	deser := messaging.NewJSONDeserializer()

	subj := saga.RemoteSubjects{
		Action:     "order.reserve.cmd",
		Compensate: "order.reserve.compensate.cmd",
	}
	saga.RegisterRemoteSubjects(ser, deser, subj)

	actionPayload := saga.RemotePayload{
		BaseCommand:       messaging.NewBaseCommand(subj.Action),
		RemotePayloadData: saga.RemotePayloadData{SagaID: "s-1", Step: "reserve", Type: "ACTION", Attempt: 1},
	}
	compPayload := saga.RemotePayload{
		BaseCommand:       messaging.NewBaseCommand(subj.Compensate),
		RemotePayloadData: saga.RemotePayloadData{SagaID: "s-1", Step: "reserve", Type: "COMPENSATE", Attempt: 1},
	}

	messages := []messaging.Message{
		actionPayload,
		saga.RemoteResultOK(actionPayload, map[string]any{"ok": true}),
		saga.RemoteResultError(actionPayload, "boom"),
		compPayload,
		saga.RemoteResultOK(compPayload, nil),
		saga.RemoteResultError(compPayload, "comp boom"),
	}

	for _, msg := range messages {
		raw, err := ser.Serialize(msg)
		require.NoError(t, err, "serialize %s", msg.MessageType())
		decoded, err := deser.Deserialize(raw)
		require.NoError(t, err, "deserialize %s", msg.MessageType())
		require.Equal(t, msg.MessageType(), decoded.MessageType())
	}
}
