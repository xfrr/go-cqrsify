package domain_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
)

func Test_SearchCriteria_AggregateIDs(t *testing.T) {
	sut := domain.SearchCriteria[string]().WithSearchAggregateIDs("1", "2", "3")
	require.ElementsMatch(t, sut.AggregateIDs(), []string{"1", "2", "3"})
}

func Test_SearchCriteria_AggregateNames(t *testing.T) {
	sut := domain.SearchCriteria[string]().WithSearchAggregateNames("test-1", "test-2", "test-3")
	require.ElementsMatch(t, sut.AggregateNames(), []string{"test-1", "test-2", "test-3"})
}

func Test_SearchCriteria_AggregateVersions(t *testing.T) {
	sut := domain.SearchCriteria[string]().WithSearchAggregateVersions(1, 2, 3)
	require.ElementsMatch(t, sut.AggregateVersions(), []domain.AggregateVersion{1, 2, 3})
}

func Test_SearchCriteria_NilSafe(t *testing.T) {
	var sut *domain.SearchCriteriaOptions[string]
	require.True(t, sut.IsEmpty())
	require.True(t, sut.Matches(domain.NewAggregate("id-1", "test")))
}

func Test_SearchCriteria_Matches(t *testing.T) {
	agg := domain.NewAggregate("id-1", "Order")
	require.NoError(t, domain.NextEvent(agg, domain.NewEvent("created", domain.CreateEventAggregateRef(agg))))
	agg.CommitEvents()

	require.True(t, domain.SearchCriteria[string]().IsEmpty())
	require.True(t, domain.SearchCriteria[string]().Matches(agg))

	byID := domain.SearchCriteria[string]().WithSearchAggregateIDs("id-1")
	require.False(t, byID.IsEmpty())
	require.True(t, byID.Matches(agg))
	require.False(t, domain.SearchCriteria[string]().WithSearchAggregateIDs("id-2").Matches(agg))

	require.True(t, domain.SearchCriteria[string]().WithSearchAggregateNames("Order").Matches(agg))
	require.False(t, domain.SearchCriteria[string]().WithSearchAggregateNames("Other").Matches(agg))

	require.True(t, domain.SearchCriteria[string]().WithSearchAggregateVersions(1).Matches(agg))
	require.False(t, domain.SearchCriteria[string]().WithSearchAggregateVersions(2).Matches(agg))
}
