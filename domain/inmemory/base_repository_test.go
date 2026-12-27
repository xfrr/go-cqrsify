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
	repo := inmemory.NewBaseAggregateRepository()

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
