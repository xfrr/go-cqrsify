package domain_test

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
)

func TestRestoreStateFromHistory_ValidHistory(t *testing.T) {
	agg := domain.NewAggregate("agg-1", "agg-test")
	events := makeEvents(agg.AggregateID(), agg.AggregateName(), 5)

	err := domain.RestoreAggregateFromHistory(agg, events)
	require.NoError(t, err)
	require.Equal(t, domain.AggregateVersion(5), agg.AggregateVersion())
}

func TestRestoreStateFromHistory_ApplyError(t *testing.T) {
	agg := domain.NewAggregate("agg-1", "agg-test")
	events := makeEvents(agg.AggregateID(), agg.AggregateName(), 2)

	applyErr := errors.New("apply failed")
	agg.HandleEvent(events[0].Name(), func(_ domain.Event) error {
		return applyErr
	})

	err := domain.RestoreAggregateFromHistory(agg, events)
	require.ErrorIs(t, err, applyErr)
}

func makeEvents(aggID, aggName string, n int) []domain.Event {
	events := make([]domain.Event, 0, n)
	agg := domain.NewAggregate(aggID, aggName)
	defer agg.ClearEvents()

	for range n {
		evt := domain.NewEvent(
			randomStr(),
			domain.CreateEventAggregateRef(agg),
		)

		agg.RecordEvent(evt)
		events = append(events, evt)
	}

	return events
}

func randomStr() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
