package inmemory_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
	"github.com/xfrr/go-cqrsify/domain/inmemory"
)

func TestBaseAggregateRepository_SaveUpdatesWithoutDuplicates(t *testing.T) {
	ctx := context.Background()
	repo := inmemory.NewBaseAggregateRepository[*domain.BaseAggregate[string], string]()

	agg1 := domain.NewAggregate("id-1", "order-v1")
	require.NoError(t, repo.Save(ctx, agg1))

	agg1Updated := domain.NewAggregate("id-1", "order-v2")
	require.NoError(t, repo.Save(ctx, agg1Updated))

	aggs, err := repo.Search(ctx, nil)
	require.NoError(t, err)
	require.Len(t, aggs, 1)
	require.Equal(t, "order-v2", aggs[0].AggregateName())

	require.NoError(t, repo.Delete(ctx, agg1Updated))

	aggsAfterDelete, err := repo.Search(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, aggsAfterDelete)
}

func TestBaseAggregateRepository_CRUDAndVersioning(t *testing.T) {
	ctx := context.Background()
	repo := inmemory.NewBaseAggregateRepository[*domain.BaseAggregate[string], string]()

	agg := domain.NewAggregate("id-1", "order")
	require.NoError(t, domain.NextEvent(agg, domain.NewEvent("created", domain.CreateEventAggregateRef(agg))))
	agg.CommitEvents()

	exists, err := repo.Exists(ctx, "id-1")
	require.NoError(t, err)
	require.False(t, exists)

	_, err = repo.Get(ctx, "id-1")
	require.ErrorIs(t, err, domain.ErrNotFound)

	existsVer, err := repo.ExistsVersion(ctx, "id-1", 1)
	require.NoError(t, err)
	require.False(t, existsVer)

	_, err = repo.GetVersion(ctx, "id-1", 1)
	require.ErrorIs(t, err, domain.ErrNotFound)

	require.NoError(t, repo.Save(ctx, agg))

	exists, err = repo.Exists(ctx, "id-1")
	require.NoError(t, err)
	require.True(t, exists)

	loaded, err := repo.Get(ctx, "id-1")
	require.NoError(t, err)
	require.Equal(t, "id-1", loaded.AggregateID())

	existsVer, err = repo.ExistsVersion(ctx, "id-1", 1)
	require.NoError(t, err)
	require.True(t, existsVer)

	existsVer, err = repo.ExistsVersion(ctx, "id-1", 2)
	require.NoError(t, err)
	require.False(t, existsVer)

	loadedVer, err := repo.GetVersion(ctx, "id-1", 1)
	require.NoError(t, err)
	require.Equal(t, domain.AggregateVersion(1), loadedVer.AggregateVersion())

	_, err = repo.GetVersion(ctx, "id-1", 2)
	require.ErrorIs(t, err, domain.ErrNotFound)

	matched, err := repo.Search(ctx, domain.SearchCriteria[string]().WithSearchAggregateNames("order"))
	require.NoError(t, err)
	require.Len(t, matched, 1)

	unmatched, err := repo.Search(ctx, domain.SearchCriteria[string]().WithSearchAggregateNames("other"))
	require.NoError(t, err)
	require.Empty(t, unmatched)
}
