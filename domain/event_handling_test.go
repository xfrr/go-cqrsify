package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
)

func TestNextEvent(t *testing.T) {
	const (
		aggID     = "agg-id"
		aggName   = "TestAggregate"
		eventID   = "evt-1"
		eventName = "test"
	)

	type mockAggregate struct {
		*domain.BaseAggregate[string]
	}

	agg := &mockAggregate{
		BaseAggregate: domain.NewAggregate(aggID, aggName),
	}

	handlerCalls := 0
	agg.HandleEvent(eventName, func(_ domain.Event) error {
		handlerCalls++
		return nil
	})

	t.Run("should return error if aggregate is nil", func(t *testing.T) {
		evt := domain.NewEvent(eventName, domain.CreateEventAggregateRef(agg))
		err := domain.NextEvent[string](
			nil,
			evt,
		)
		require.ErrorIs(t, err, domain.ErrNilAggregate)
	})

	t.Run("should return error if event is nil", func(t *testing.T) {
		err := domain.NextEvent(agg, nil)
		require.ErrorIs(t, err, domain.ErrNilEvent)
		require.Empty(t, agg.AggregateEvents())
	})

	t.Run("should return handler error and not record event when ApplyEvent fails", func(t *testing.T) {
		handlerErr := errors.New("handler failed")
		failingAgg := domain.NewAggregate(aggID, aggName)
		failingAgg.HandleEvent(eventName, func(_ domain.Event) error {
			return handlerErr
		})

		evt := domain.NewEvent(eventName, domain.CreateEventAggregateRef(failingAgg))
		err := domain.NextEvent(failingAgg, evt)
		require.ErrorIs(t, err, handlerErr)
		require.Empty(t, failingAgg.AggregateEvents())
	})

	t.Run("should create and record a new event successfully", func(t *testing.T) {
		evt := domain.NewEvent(eventName, domain.CreateEventAggregateRef(agg))
		err := domain.NextEvent(agg, evt)
		require.NoError(t, err)
		require.Len(t, agg.AggregateEvents(), 1)
		require.Equal(t, 1, handlerCalls)

		// apply second event
		evt2 := domain.NewEvent(eventName, domain.CreateEventAggregateRef(agg))
		err = domain.NextEvent(agg, evt2)
		require.NoError(t, err)
		require.Len(t, agg.AggregateEvents(), 2)
		require.Equal(t, 2, handlerCalls)
	})
}

func TestHandleEventAndOptions(t *testing.T) {
	type customEvent struct {
		domain.BaseEvent
		Value string
	}

	t.Run("invokes typed handler and returns InvalidEventTypeError on mismatch", func(t *testing.T) {
		agg := domain.NewAggregate("agg-1", "Order")
		var received string
		domain.HandleEvent(agg, "custom.event", func(_ *domain.BaseAggregate[string], e customEvent) error {
			received = e.Value
			return nil
		})

		ts := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
		validEvt := customEvent{
			BaseEvent: domain.NewEvent("custom.event", domain.CreateEventAggregateRef(agg), domain.WithEventTimestamp(ts)),
			Value:     "hello",
		}
		require.Equal(t, ts, validEvt.Timestamp())

		require.NoError(t, domain.NextEvent(agg, validEvt))
		require.Equal(t, "hello", received)

		wrongEvt := domain.NewEvent("custom.event", domain.CreateEventAggregateRef(agg))
		err := domain.NextEvent(agg, wrongEvt)
		var typeErr domain.InvalidEventTypeError
		require.ErrorAs(t, err, &typeErr)
		require.Contains(t, typeErr.Error(), "invalid event type")
	})

	t.Run("works with non-string comparable aggregate IDs", func(t *testing.T) {
		agg := domain.NewAggregate(42, "NumericOrder")
		var received string
		domain.HandleEvent(agg, "custom.event", func(_ *domain.BaseAggregate[int], e customEvent) error {
			received = e.Value
			return nil
		})

		evt := customEvent{
			BaseEvent: domain.NewEvent("custom.event", domain.CreateEventAggregateRef(agg)),
			Value:     "typed-int-id",
		}
		require.NoError(t, domain.NextEvent(agg, evt))
		require.Equal(t, "typed-int-id", received)
	})
}
