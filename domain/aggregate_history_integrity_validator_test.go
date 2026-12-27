package domain_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
)

func TestVerifyHistoryIntegrity_ValidHistory(t *testing.T) {
	agg := domain.NewAggregate("agg-test-id", "agg-test-name")
	events := makeEvents(agg.AggregateID(), agg.AggregateName(), 5)
	agg.ClearEvents()

	err := domain.VerifyHistoryIntegrity(agg, events)
	require.NoError(t, err)
}

func TestVerifyHistoryIntegrity_InvalidHistory_InvalidAggregateID(t *testing.T) {
	agg := domain.NewAggregate("agg-test-id", "agg-test-name")
	events := makeEvents(agg.AggregateID(), agg.AggregateName(), 5)
	agg.ClearEvents()

	// Modify the events to have an invalid aggregate ID
	for i := range events {
		events[i] = domain.NewEvent("event-1", domain.CreateEventAggregateRef(domain.NewAggregate("invalid-agg-id", "agg-test-name")))
	}

	err := domain.VerifyHistoryIntegrity(agg, events)
	require.ErrorIs(t, err, domain.ErrAggregateIDMismatch)
}

func TestVerifyHistoryIntegrity_InvalidHistory_InvalidAggregateName(t *testing.T) {
	agg := domain.NewAggregate("agg-test-id", "agg-test-name")
	events := makeEvents(agg.AggregateID(), agg.AggregateName(), 5)
	agg.ClearEvents()

	// Modify the events to have an invalid aggregate name
	for i := range events {
		events[i] = domain.NewEvent("event-1", domain.CreateEventAggregateRef(domain.NewAggregate("agg-test-id", "invalid-agg-name")))
	}

	err := domain.VerifyHistoryIntegrity(agg, events)
	require.ErrorIs(t, err, domain.ErrAggregateNameMismatch)
}

func TestVerifyHistoryIntegrity_InvalidHistory_UnexpectedVersion(t *testing.T) {
	agg := domain.NewAggregate("agg-test-id", "agg-test-name")
	agg.RecordEvent(domain.NewEvent("event-1", domain.CreateEventAggregateRef(agg)))
	events := makeEvents(agg.AggregateID(), agg.AggregateName(), 5)

	expectedError := domain.NewHistoryIntegrityError("history integrity error")
	err := domain.VerifyHistoryIntegrity(agg, events)
	require.ErrorAs(t, err, &expectedError)
	require.Contains(t, err.Error(), "VERSION_MISMATCH")
}

func TestVerifyHistoryIntegrity_InputValidation(t *testing.T) {
	t.Run("nil aggregate", func(t *testing.T) {
		err := domain.VerifyHistoryIntegrity[string](nil, domain.History{})
		require.ErrorIs(t, err, domain.ErrNilAggregate)
	})

	t.Run("empty history", func(t *testing.T) {
		agg := domain.NewAggregate("agg-1", "Order")
		err := domain.VerifyHistoryIntegrity(agg, domain.History{})
		require.ErrorIs(t, err, domain.ErrEmptyEventHistory)
	})

	t.Run("nil event in history", func(t *testing.T) {
		agg := domain.NewAggregate("agg-1", "Order")
		err := domain.VerifyHistoryIntegrity(agg, domain.History{nil})
		require.Error(t, err)
		require.Contains(t, err.Error(), "NIL_EVENT")
	})

	t.Run("nil aggregate reference in event", func(t *testing.T) {
		agg := domain.NewAggregate("agg-1", "Order")
		evt := domain.NewEvent("broken", nil)
		err := domain.VerifyHistoryIntegrity(agg, domain.History{evt})
		require.Error(t, err)
		require.Contains(t, err.Error(), "NIL_EVENT_REF")
	})
}
