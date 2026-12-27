package domain_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
)

type stubEventStore struct {
	searchEvents []domain.Event
}

func (s *stubEventStore) Save(_ context.Context, _ []domain.Event) error {
	return nil
}

func (s *stubEventStore) RetrieveMany(_ context.Context, _ string, _ ...domain.RetrieveEventsOption) ([]domain.Event, error) {
	return nil, nil
}

func (s *stubEventStore) Search(_ context.Context, _ *domain.SearchCriteriaOptions) ([]domain.Event, error) {
	return s.searchEvents, nil
}

func TestEventSourceRepository_Search(t *testing.T) {
	ctx := context.Background()

	t.Run("restores aggregates when events are returned out of version order", func(t *testing.T) {
		evt2 := domain.NewEvent("evt.two", domain.NewEventAggregateReference("agg-1", "Order", 2))
		evt1 := domain.NewEvent("evt.one", domain.NewEventAggregateReference("agg-1", "Order", 1))

		repo := domain.NewEventSourceRepository[string](&stubEventStore{
			searchEvents: []domain.Event{evt2, evt1},
		})

		aggs, err := repo.Search(ctx, domain.SearchCriteria())
		require.NoError(t, err)
		require.Len(t, aggs, 1)
		require.Equal(t, "agg-1", aggs[0].AggregateID())
		require.Equal(t, domain.AggregateVersion(2), aggs[0].AggregateVersion())
	})

	t.Run("returns error on nil event", func(t *testing.T) {
		repo := domain.NewEventSourceRepository[string](&stubEventStore{
			searchEvents: []domain.Event{nil},
		})

		_, err := repo.Search(ctx, domain.SearchCriteria())
		require.ErrorIs(t, err, domain.ErrNilEvent)
	})

	t.Run("returns error on event with nil aggregate ref", func(t *testing.T) {
		evt := domain.NewEvent("evt.broken", nil)
		repo := domain.NewEventSourceRepository[string](&stubEventStore{
			searchEvents: []domain.Event{evt},
		})

		_, err := repo.Search(ctx, domain.SearchCriteria())
		require.Error(t, err)
		require.Contains(t, err.Error(), "nil aggregate reference")
	})
}
