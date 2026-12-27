package inmemory_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"

	inmemory "github.com/xfrr/go-cqrsify/domain/inmemory"
)

func TestNewRepository(t *testing.T) {
	sut := inmemory.NewEventSourcedAggregateRepository[string]()
	require.NotNil(t, sut, "NewInMemory() should not return nil")
}

func TestInMemory_Delete(t *testing.T) {
	sut := inmemory.NewEventSourcedAggregateRepository[string]()
	ctx := context.Background()

	agg := domain.NewAggregate("1", "test")
	require.NotNil(t, agg, "expected aggregate to not be nil")

	// add and apply multiple events to the aggregate
	evt1 := domain.NewEvent("cname", domain.CreateEventAggregateRef(agg))
	require.NoError(t, domain.NextEvent(agg, evt1))
	evt2 := domain.NewEvent("cname", domain.CreateEventAggregateRef(agg))
	require.NoError(t, domain.NextEvent(agg, evt2))

	// save another aggregate to ensure its events remain intact
	other := domain.NewAggregate("2", "other")
	require.NoError(t, domain.NextEvent(other, domain.NewEvent("cname", domain.CreateEventAggregateRef(other))))

	// save both aggregates
	require.NoError(t, sut.Save(ctx, agg), "Save() error = %v, want nil")
	require.NoError(t, sut.Save(ctx, other), "Save() error = %v, want nil")

	// delete the first aggregate
	require.NoError(t, sut.Delete(ctx, agg), "Delete() error = %v, want nil")

	exists, err := sut.Exists(ctx, agg)
	require.NoError(t, err)
	require.False(t, exists)

	aggs, err := sut.Search(ctx, domain.SearchCriteria[string]())
	require.NoError(t, err)
	require.Len(t, aggs, 1)
	require.Equal(t, "2", aggs[0].AggregateID())
}

func TestInMemory_Exists(t *testing.T) {
	sut := inmemory.NewEventSourcedAggregateRepository[string]()
	ctx := context.Background()

	agg := domain.NewAggregate("1", "test")
	require.NotNil(t, agg, "expected aggregate to not be nil")

	// save the aggregate
	require.NoError(t, sut.Save(ctx, agg), "Save() error = %v, want nil")

	// check if the aggregate exists
	exists, err := sut.Exists(ctx, agg)
	require.NoError(t, err, "Exists() error = %v, want nil", err)
	require.True(t, exists, "Exists() = %v, want %v", exists, true)
}

func TestInMemory_ExistsVersion(t *testing.T) {
	sut := inmemory.NewEventSourcedAggregateRepository[string]()
	ctx := context.Background()

	agg := domain.NewAggregate("1", "test")
	require.NotNil(t, agg, "expected aggregate to not be nil")

	// save the aggregate
	err := sut.Save(ctx, agg)
	require.NoError(t, err, "Save() error = %v, want nil", err)

	// check if the aggregate exists
	exists, err := sut.ExistsVersion(ctx, agg, 0)
	require.NoError(t, err, "ExistsVersion() error = %v, want nil", err)
	require.True(t, exists, "ExistsVersion() = %v, want %v", exists, true)
}

func TestInMemory_Load(t *testing.T) {
	sut := inmemory.NewEventSourcedAggregateRepository[string]()
	ctx := context.Background()

	agg := domain.NewAggregate("1", "test")
	require.NotNil(t, agg, "expected aggregate to not be nil")

	// add and apply a event to the aggregate
	evt := domain.NewEvent("cname", domain.CreateEventAggregateRef(agg))
	require.NoError(t, domain.NextEvent(agg, evt))

	// save the aggregate
	err := sut.Save(ctx, agg)
	require.NoError(t, err, "Save() error = %v, want nil", err)

	// set new aggregate to avoid version conflicts
	expectedAgg := domain.NewAggregate("1", "test")

	// load the aggregate
	err = sut.Load(ctx, expectedAgg)
	require.NoError(t, err, "Load() error = %v, want nil", err)
	assert.Equal(t, agg.AggregateID(), expectedAgg.AggregateID(), "expected aggregate id to be %s, got %s", agg.AggregateID(), expectedAgg.AggregateID())
	assert.Equal(t, domain.AggregateVersion(1), expectedAgg.AggregateVersion(), "expected aggregate version to be 1, got %d", expectedAgg.AggregateVersion())
	assert.Empty(t, expectedAgg.AggregateEvents(), "expected aggregate events to be empty, got %d", len(expectedAgg.AggregateEvents()))
}

func TestInMemory_LoadVersion(t *testing.T) {
	sut := inmemory.NewEventSourcedAggregateRepository[string]()
	ctx := context.Background()

	agg := domain.NewAggregate("1", "test")
	require.NotNil(t, agg, "expected aggregate to not be nil")

	// add and apply a event to the aggregate
	evt := domain.NewEvent("cname", domain.CreateEventAggregateRef(agg))
	require.NoError(t, domain.NextEvent(agg, evt))

	// save the aggregate
	err := sut.Save(ctx, agg)
	require.NoError(t, err, "Save() error = %v, want nil", err)

	// load the aggregate
	agg2 := domain.NewAggregate("1", "test")
	err = sut.LoadVersion(ctx, agg2, 1)
	require.NoError(t, err, "LoadVersion() error = %v, want nil", err)
	assert.Equal(t, agg.AggregateID(), agg2.AggregateID(), "expected aggregate id to be %s, got %s", agg.AggregateID(), agg2.AggregateID())
	assert.Equal(t, domain.AggregateVersion(1), agg2.AggregateVersion(), "expected aggregate version to be 1, got %d", agg2.AggregateVersion())
	assert.Empty(t, agg2.AggregateEvents(), "expected aggregate events to be empty, got %d", len(agg2.AggregateEvents()))
	assert.Equal(t, agg.AggregateName(), agg2.AggregateName(), "expected aggregate name to be %s, got %s", agg.AggregateName(), agg2.AggregateName())
}

func TestInMemory_Search(t *testing.T) {
	ctx := context.Background()

	sut := newEventSourcedAggregateRepositoryWithAggregates(
		t,
		domain.NewAggregate("id-1", "test-1"),
		domain.NewAggregate("id-2", "test-2"),
		domain.NewAggregate("id-3", "test-3"),
	)

	t.Run("should return all aggregates when no criteria is provided", func(t *testing.T) {
		aggs, err := sut.Search(ctx, domain.SearchCriteria[string]())
		require.NoError(t, err, "Search() error = %v, want nil", err)

		expectedN := 3
		require.Len(t, aggs, expectedN, "expected %d aggregates, got %d", expectedN, len(aggs))
	})

	t.Run("should return aggregates with provided ids", func(t *testing.T) {
		ids := []string{"id-1", "id-2"}
		aggs, err := sut.Search(ctx, domain.SearchCriteria[string]().WithSearchAggregateIDs(ids...))
		require.NoError(t, err, "Search() error = %v, want nil", err)

		expectedN := 2
		require.Len(t, aggs, expectedN, "expected %d aggregates, got %d", expectedN, len(aggs))

		expected := ids
		for i, agg := range aggs {
			assert.Contains(t, expected, agg.AggregateID(), "expected aggregate id to be %s, got %s", expected[i], agg.AggregateID())
		}
	})

	t.Run("should return aggregates with provided names", func(t *testing.T) {
		names := []string{"test-1", "test-2"}
		aggs, err := sut.Search(ctx, domain.SearchCriteria[string]().WithSearchAggregateNames(names...))
		require.NoError(t, err, "Search() error = %v, want nil", err)

		expectedN := 2
		require.Len(t, aggs, expectedN, "expected %d aggregates, got %d", expectedN, len(aggs))

		expected := names
		for i, agg := range aggs {
			assert.Contains(t, expected, agg.AggregateName(), "expected aggregate name to be %s, got %s", expected[i], agg.AggregateName())
		}
	})

	t.Run("should return aggregates with provided versions", func(t *testing.T) {
		version := domain.AggregateVersion(1)
		aggs, err := sut.Search(ctx, domain.SearchCriteria[string]().WithSearchAggregateVersions(version))
		require.NoError(t, err, "Search() error = %v, want nil", err)

		expectedN := 3
		require.Len(t, aggs, expectedN, "expected %d aggregates, got %d", expectedN, len(aggs))

		expectedV := version
		for _, agg := range aggs {
			versionedAgg, ok := agg.(domain.VersionedAggregate[string])
			require.True(t, ok, "expected aggregate to be versioned, got %T", agg)
			require.Equal(t, expectedV, versionedAgg.AggregateVersion(), "expected aggregate version to be %d, got %d", expectedV, versionedAgg.AggregateVersion())
		}
	})

	t.Run("should return aggregates with version greater than 1", func(t *testing.T) {
		repo := inmemory.NewEventSourcedAggregateRepository[string]()
		aggV1 := domain.NewAggregate("id-v1", "order")
		require.NoError(t, domain.NextEvent(aggV1, domain.NewEvent("created", domain.CreateEventAggregateRef(aggV1))))
		require.NoError(t, repo.Save(ctx, aggV1))

		aggV2 := domain.NewAggregate("id-v2", "order")
		require.NoError(t, domain.NextEvent(aggV2, domain.NewEvent("created", domain.CreateEventAggregateRef(aggV2))))
		require.NoError(t, domain.NextEvent(aggV2, domain.NewEvent("updated", domain.CreateEventAggregateRef(aggV2))))
		require.NoError(t, repo.Save(ctx, aggV2))

		aggs, err := repo.Search(ctx, domain.SearchCriteria[string]().WithSearchAggregateVersions(2))
		require.NoError(t, err)
		require.Len(t, aggs, 1)
		require.Equal(t, "id-v2", aggs[0].AggregateID())
		require.Equal(t, domain.AggregateVersion(2), aggs[0].AggregateVersion())
	})
}

func TestInMemory_Save(t *testing.T) {
	sut := inmemory.NewEventSourcedAggregateRepository[string]()
	ctx := context.Background()

	agg := domain.NewAggregate("1", "test")
	require.NotNil(t, agg, "expected aggregate to not be nil")

	// save the aggregate
	err := sut.Save(ctx, agg)
	require.NoError(t, err, "Save() error = %v, want nil", err)

	t.Run("returns context error when context is canceled", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		saveErr := sut.Save(canceledCtx, domain.NewAggregate("2", "test"))
		require.ErrorIs(t, saveErr, context.Canceled)
	})

	t.Run("returns ErrConcurrencyConflict on stale version write", func(t *testing.T) {
		repo := inmemory.NewEventSourcedAggregateRepository[string]()
		initial := domain.NewAggregate("agg-1", "order")
		require.NoError(t, domain.NextEvent(initial, domain.NewEvent("created", domain.CreateEventAggregateRef(initial))))
		require.NoError(t, repo.Save(ctx, initial))

		writer1 := domain.NewAggregate("agg-1", "order")
		writer2 := domain.NewAggregate("agg-1", "order")
		require.NoError(t, repo.Load(ctx, writer1))
		require.NoError(t, repo.Load(ctx, writer2))

		require.NoError(t, domain.NextEvent(writer1, domain.NewEvent("updated", domain.CreateEventAggregateRef(writer1))))
		require.NoError(t, domain.NextEvent(writer2, domain.NewEvent("updated", domain.CreateEventAggregateRef(writer2))))

		require.NoError(t, repo.Save(ctx, writer1))
		saveErr := repo.Save(ctx, writer2)
		require.ErrorIs(t, saveErr, domain.ErrConcurrencyConflict)
	})

	t.Run("allows only one concurrent writer on same version", func(t *testing.T) {
		repo := inmemory.NewEventSourcedAggregateRepository[string]()
		initial := domain.NewAggregate("agg-race", "order")
		require.NoError(t, domain.NextEvent(initial, domain.NewEvent("created", domain.CreateEventAggregateRef(initial))))
		require.NoError(t, repo.Save(ctx, initial))

		const workers = 10
		copies := make([]*domain.BaseAggregate[string], workers)
		for i := range workers {
			aggCopy := domain.NewAggregate("agg-race", "order")
			require.NoError(t, repo.Load(ctx, aggCopy))
			require.NoError(t, domain.NextEvent(aggCopy, domain.NewEvent("updated", domain.CreateEventAggregateRef(aggCopy))))
			copies[i] = aggCopy
		}

		var successes atomic.Int32
		var conflicts atomic.Int32
		var wg sync.WaitGroup

		for _, aggCopy := range copies {
			wg.Add(1)
			go func(a *domain.BaseAggregate[string]) {
				defer wg.Done()
				saveErr := repo.Save(ctx, a)
				if saveErr == nil {
					successes.Add(1)
					return
				}
				if assert.ErrorIs(t, saveErr, domain.ErrConcurrencyConflict) {
					conflicts.Add(1)
				}
			}(aggCopy)
		}
		wg.Wait()

		require.Equal(t, int32(1), successes.Load())
		require.Equal(t, int32(workers-1), conflicts.Load())
	})

	t.Run("Load returns ErrNotFound with aggregate ID", func(t *testing.T) {
		repo := inmemory.NewEventSourcedAggregateRepository[string]()
		loadErr := repo.Load(ctx, domain.NewAggregate("missing-42", "order"))
		require.ErrorIs(t, loadErr, domain.ErrNotFound)
		require.Contains(t, loadErr.Error(), "missing-42")
	})

	t.Run("supports non-string comparable aggregate IDs", func(t *testing.T) {
		repo := inmemory.NewEventSourcedAggregateRepository[int]()
		intAgg := domain.NewAggregate(101, "numeric-order")
		require.NoError(t, domain.NextEvent(intAgg, domain.NewEvent("created", domain.CreateEventAggregateRef(intAgg))))
		require.NoError(t, repo.Save(ctx, intAgg))

		aggs, searchErr := repo.Search(ctx, domain.SearchCriteria[int]().WithSearchAggregateIDs(101))
		require.NoError(t, searchErr)
		require.Len(t, aggs, 1)
		require.Equal(t, 101, aggs[0].AggregateID())

		require.NoError(t, repo.Delete(ctx, intAgg))
		exists, existsErr := repo.Exists(ctx, intAgg)
		require.NoError(t, existsErr)
		require.False(t, exists)
	})
}

func newEventSourcedAggregateRepositoryWithAggregates(t *testing.T, aggregates ...domain.EventSourcedAggregate[string]) *inmemory.EventSourcedAggregateRepository[string] {
	repo := inmemory.NewEventSourcedAggregateRepository[string]()
	for _, agg := range aggregates {
		evt := domain.NewEvent(
			"test.name",
			domain.CreateEventAggregateRef(agg),
		)

		err := domain.NextEvent(agg, evt)
		require.NoError(t, err, "failed to raise event: %v", err)

		err = repo.Save(context.Background(), agg)
		require.NoError(t, err, "failed to save aggregate: %v", err)
	}
	return repo
}
