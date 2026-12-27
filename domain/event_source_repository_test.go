package domain_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
)

type stubEventStore struct {
	savedEvents  []domain.Event
	saveErr      error
	retrieveEvts []domain.Event
	retrieveErr  error
	retrieveOpts domain.RetrieveEventsOptions
	searchEvents []domain.Event
	searchErr    error
}

func (s *stubEventStore) Save(_ context.Context, events []domain.Event) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.savedEvents = append(s.savedEvents, events...)
	return nil
}

func (s *stubEventStore) RetrieveMany(_ context.Context, _ string, opts ...domain.RetrieveEventsOption) ([]domain.Event, error) {
	s.retrieveOpts = domain.RetrieveEventsOptions{}
	for _, opt := range opts {
		opt(&s.retrieveOpts)
	}
	if s.retrieveErr != nil {
		return nil, s.retrieveErr
	}
	return s.retrieveEvts, nil
}

func (s *stubEventStore) Search(_ context.Context, _ *domain.SearchCriteriaOptions[string]) ([]domain.Event, error) {
	if s.searchErr != nil {
		return nil, s.searchErr
	}
	return s.searchEvents, nil
}

func TestEventSourceRepository_Exists(t *testing.T) {
	ctx := context.Background()
	agg := domain.NewAggregate("agg-1", "Order")

	t.Run("returns true when event at version 1 exists", func(t *testing.T) {
		store := &stubEventStore{
			retrieveEvts: []domain.Event{
				domain.NewEvent("created", domain.NewEventAggregateReference("agg-1", "Order", 1)),
			},
		}
		repo := domain.NewEventSourceRepository[string](store)

		exists, err := repo.Exists(ctx, agg)
		require.NoError(t, err)
		require.True(t, exists)
		require.Equal(t, 1, store.retrieveOpts.FromVersion)
		require.Equal(t, 1, store.retrieveOpts.ToVersion)
	})

	t.Run("returns false when no events exist", func(t *testing.T) {
		repo := domain.NewEventSourceRepository[string](&stubEventStore{})

		exists, err := repo.Exists(ctx, agg)
		require.NoError(t, err)
		require.False(t, exists)
	})

	t.Run("propagates store error", func(t *testing.T) {
		storeErr := errors.New("store failure")
		repo := domain.NewEventSourceRepository[string](&stubEventStore{retrieveErr: storeErr})

		exists, err := repo.Exists(ctx, agg)
		require.ErrorIs(t, err, storeErr)
		require.False(t, exists)
	})
}

func TestEventSourceRepository_ExistsVersion(t *testing.T) {
	ctx := context.Background()
	agg := domain.NewAggregate("agg-1", "Order")

	t.Run("returns true when requested version exists", func(t *testing.T) {
		store := &stubEventStore{
			retrieveEvts: []domain.Event{
				domain.NewEvent("updated", domain.NewEventAggregateReference("agg-1", "Order", 3)),
			},
		}
		repo := domain.NewEventSourceRepository[string](store)

		exists, err := repo.ExistsVersion(ctx, agg, 3)
		require.NoError(t, err)
		require.True(t, exists)
		require.Equal(t, 3, store.retrieveOpts.FromVersion)
		require.Equal(t, 3, store.retrieveOpts.ToVersion)
	})

	t.Run("propagates store error", func(t *testing.T) {
		storeErr := errors.New("store failure")
		repo := domain.NewEventSourceRepository[string](&stubEventStore{retrieveErr: storeErr})

		_, err := repo.ExistsVersion(ctx, agg, 2)
		require.ErrorIs(t, err, storeErr)
	})
}

func TestEventSourceRepository_Load(t *testing.T) {
	ctx := context.Background()

	t.Run("restores aggregate from retrieved events", func(t *testing.T) {
		agg := domain.NewAggregate("agg-1", "Order")
		store := &stubEventStore{
			retrieveEvts: []domain.Event{
				domain.NewEvent("created", domain.NewEventAggregateReference("agg-1", "Order", 1)),
				domain.NewEvent("updated", domain.NewEventAggregateReference("agg-1", "Order", 2)),
			},
		}
		repo := domain.NewEventSourceRepository[string](store)

		require.NoError(t, repo.Load(ctx, agg))
		require.Equal(t, domain.AggregateVersion(2), agg.AggregateVersion())
		require.Empty(t, agg.AggregateEvents())
	})

	t.Run("returns ErrNotFound when no events are retrieved", func(t *testing.T) {
		agg := domain.NewAggregate("agg-404", "Order")
		repo := domain.NewEventSourceRepository[string](&stubEventStore{})

		err := repo.Load(ctx, agg)
		require.ErrorIs(t, err, domain.ErrNotFound)
		require.Contains(t, err.Error(), "agg-404")
	})

	t.Run("propagates store error", func(t *testing.T) {
		storeErr := errors.New("db down")
		repo := domain.NewEventSourceRepository[string](&stubEventStore{retrieveErr: storeErr})

		err := repo.Load(ctx, domain.NewAggregate("agg-1", "Order"))
		require.ErrorIs(t, err, storeErr)
	})
}

func TestEventSourceRepository_LoadVersion(t *testing.T) {
	ctx := context.Background()

	t.Run("loads events up to requested version", func(t *testing.T) {
		agg := domain.NewAggregate("agg-1", "Order")
		store := &stubEventStore{
			retrieveEvts: []domain.Event{
				domain.NewEvent("created", domain.NewEventAggregateReference("agg-1", "Order", 1)),
			},
		}
		repo := domain.NewEventSourceRepository[string](store)

		require.NoError(t, repo.LoadVersion(ctx, agg, 1))
		require.Equal(t, 1, store.retrieveOpts.ToVersion)
		require.Equal(t, domain.AggregateVersion(1), agg.AggregateVersion())
	})

	t.Run("returns ErrNotFound when no events exist", func(t *testing.T) {
		repo := domain.NewEventSourceRepository[string](&stubEventStore{})

		err := repo.LoadVersion(ctx, domain.NewAggregate("agg-404", "Order"), 2)
		require.ErrorIs(t, err, domain.ErrNotFound)
	})

	t.Run("propagates store error", func(t *testing.T) {
		storeErr := errors.New("read failed")
		repo := domain.NewEventSourceRepository[string](&stubEventStore{retrieveErr: storeErr})

		err := repo.LoadVersion(ctx, domain.NewAggregate("agg-1", "Order"), 2)
		require.ErrorIs(t, err, storeErr)
	})
}

func TestEventSourceRepository_Save(t *testing.T) {
	ctx := context.Background()

	t.Run("saves uncommitted events and commits aggregate", func(t *testing.T) {
		store := &stubEventStore{}
		repo := domain.NewEventSourceRepository[string](store)

		agg := domain.NewAggregate("agg-1", "Order")
		require.NoError(t, domain.NextEvent(agg, domain.NewEvent("created", domain.CreateEventAggregateRef(agg))))

		require.NoError(t, repo.Save(ctx, agg))
		require.Len(t, store.savedEvents, 1)
		require.Empty(t, agg.AggregateEvents())
		require.Equal(t, domain.AggregateVersion(1), agg.AggregateVersion())
	})

	t.Run("propagates store error without committing events", func(t *testing.T) {
		storeErr := errors.New("write failed")
		repo := domain.NewEventSourceRepository[string](&stubEventStore{saveErr: storeErr})

		agg := domain.NewAggregate("agg-1", "Order")
		require.NoError(t, domain.NextEvent(agg, domain.NewEvent("created", domain.CreateEventAggregateRef(agg))))

		err := repo.Save(ctx, agg)
		require.ErrorIs(t, err, storeErr)
		require.Len(t, agg.AggregateEvents(), 1)
		require.Equal(t, domain.AggregateVersion(0), agg.AggregateVersion())
	})
}

func TestEventSourceRepository_Search(t *testing.T) {
	ctx := context.Background()

	t.Run("returns nil when search yields no events", func(t *testing.T) {
		repo := domain.NewEventSourceRepository[string](&stubEventStore{})

		aggs, err := repo.Search(ctx, domain.SearchCriteria[string]())
		require.NoError(t, err)
		require.Nil(t, aggs)
	})

	t.Run("propagates search error", func(t *testing.T) {
		searchErr := errors.New("search failed")
		repo := domain.NewEventSourceRepository[string](&stubEventStore{searchErr: searchErr})

		_, err := repo.Search(ctx, domain.SearchCriteria[string]())
		require.ErrorIs(t, err, searchErr)
	})

	t.Run("restores aggregates when events are returned out of version order", func(t *testing.T) {
		evt2 := domain.NewEvent("evt.two", domain.NewEventAggregateReference("agg-1", "Order", 2))
		evt1 := domain.NewEvent("evt.one", domain.NewEventAggregateReference("agg-1", "Order", 1))

		repo := domain.NewEventSourceRepository[string](&stubEventStore{
			searchEvents: []domain.Event{evt2, evt1},
		})

		aggs, err := repo.Search(ctx, domain.SearchCriteria[string]())
		require.NoError(t, err)
		require.Len(t, aggs, 1)
		require.Equal(t, "agg-1", aggs[0].AggregateID())
		require.Equal(t, domain.AggregateVersion(2), aggs[0].AggregateVersion())
	})

	t.Run("uses custom aggregate factory to hydrate concrete aggregates", func(t *testing.T) {
		type customOrder struct {
			*domain.BaseAggregate[string]
			applied int
		}

		evt1 := domain.NewEvent("order.created", domain.NewEventAggregateReference("agg-1", "Order", 1))
		repo := domain.NewEventSourceRepository[string](
			&stubEventStore{searchEvents: []domain.Event{evt1}},
			domain.WithAggregateFactory(func(id, name string) domain.EventSourcedAggregate[string] {
				order := &customOrder{BaseAggregate: domain.NewAggregate(id, name)}
				order.HandleEvent("order.created", func(_ domain.Event) error {
					order.applied++
					return nil
				})
				return order
			}),
		)

		aggs, err := repo.Search(ctx, domain.SearchCriteria[string]())
		require.NoError(t, err)
		require.Len(t, aggs, 1)

		order, ok := aggs[0].(*customOrder)
		require.True(t, ok)
		require.Equal(t, 1, order.applied)
	})

	t.Run("returns error on nil event", func(t *testing.T) {
		repo := domain.NewEventSourceRepository[string](&stubEventStore{
			searchEvents: []domain.Event{nil},
		})

		_, err := repo.Search(ctx, domain.SearchCriteria[string]())
		require.ErrorIs(t, err, domain.ErrNilEvent)
	})

	t.Run("returns error on event with nil aggregate ref", func(t *testing.T) {
		evt := domain.NewEvent("evt.broken", nil)
		repo := domain.NewEventSourceRepository[string](&stubEventStore{
			searchEvents: []domain.Event{evt},
		})

		_, err := repo.Search(ctx, domain.SearchCriteria[string]())
		require.Error(t, err)
		require.Contains(t, err.Error(), "nil aggregate reference")
	})

	t.Run("returns error on mismatched aggregate ID type", func(t *testing.T) {
		evt := domain.NewEvent("evt.int", domain.NewEventAggregateReference(123, "Order", 1))
		repo := domain.NewEventSourceRepository[string](&stubEventStore{
			searchEvents: []domain.Event{evt},
		})

		_, err := repo.Search(ctx, domain.SearchCriteria[string]())
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid aggregate ID type")
	})

	t.Run("applies RetrieveEventsBatchSize option", func(t *testing.T) {
		var opts domain.RetrieveEventsOptions
		domain.RetrieveEventsBatchSize(50)(&opts)
		require.Equal(t, 50, opts.BatchSize)
	})
}
