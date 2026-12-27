package inmemory

import (
	"context"
	"sync"

	"github.com/xfrr/go-cqrsify/domain"
)

var (
	_ domain.Repository[domain.Aggregate[string], string]                   = (*BaseAggregateRepository[domain.Aggregate[string], string])(nil)
	_ domain.SearchableRepository[domain.Aggregate[string], string]         = (*BaseAggregateRepository[domain.Aggregate[string], string])(nil)
	_ domain.VersionedRepository[domain.VersionedAggregate[string], string] = (*BaseAggregateRepository[domain.VersionedAggregate[string], string])(nil)
)

type BaseAggregateRepository[T domain.Aggregate[ID], ID comparable] struct {
	mu              sync.RWMutex
	aggregates      []T
	aggregatesIndex map[ID]T
}

func NewBaseAggregateRepository[T domain.Aggregate[ID], ID comparable]() *BaseAggregateRepository[T, ID] {
	return &BaseAggregateRepository[T, ID]{
		aggregates:      make([]T, 0),
		aggregatesIndex: make(map[ID]T),
	}
}

func (repo *BaseAggregateRepository[T, ID]) Exists(_ context.Context, id ID) (bool, error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	_, exists := repo.aggregatesIndex[id]
	return exists, nil
}

func (repo *BaseAggregateRepository[T, ID]) Save(_ context.Context, agg T) error {
	repo.mu.Lock()
	defer repo.mu.Unlock()

	id := agg.AggregateID()
	if _, exists := repo.aggregatesIndex[id]; exists {
		for i, existing := range repo.aggregates {
			if existing.AggregateID() == id {
				repo.aggregates[i] = agg
				break
			}
		}
	} else {
		repo.aggregates = append(repo.aggregates, agg)
	}
	repo.aggregatesIndex[id] = agg
	return nil
}

// Delete removes an aggregate by its instance.
func (repo *BaseAggregateRepository[T, ID]) Delete(_ context.Context, agg T) error {
	repo.mu.Lock()
	defer repo.mu.Unlock()

	id := agg.AggregateID()

	// Remove from index
	delete(repo.aggregatesIndex, id)

	// Remove from slice
	for i, a := range repo.aggregates {
		if a.AggregateID() == id {
			repo.aggregates = append(repo.aggregates[:i], repo.aggregates[i+1:]...)
			break
		}
	}
	return nil
}

// Get retrieves an aggregate by its ID.
func (repo *BaseAggregateRepository[T, ID]) Get(_ context.Context, id ID) (T, error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	loadedAgg, exists := repo.aggregatesIndex[id]
	if !exists {
		var zero T
		return zero, domain.NewNotFoundError(id)
	}

	return loadedAgg, nil
}

// Search retrieves aggregates based on the provided search criteria.
func (repo *BaseAggregateRepository[T, ID]) Search(_ context.Context, criteria *domain.SearchCriteriaOptions[ID]) ([]T, error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	var results []T
	for _, agg := range repo.aggregates {
		if criteria.Matches(agg) {
			results = append(results, agg)
		}
	}
	return results, nil
}

func (repo *BaseAggregateRepository[T, ID]) ExistsVersion(_ context.Context, id ID, version domain.AggregateVersion) (bool, error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	loadedAgg, exists := repo.aggregatesIndex[id]
	if !exists {
		return false, nil
	}

	versionedAgg, ok := any(loadedAgg).(domain.VersionedAggregate[ID])
	if !ok {
		return false, nil
	}

	return versionedAgg.AggregateVersion() >= version, nil
}

func (repo *BaseAggregateRepository[T, ID]) GetVersion(_ context.Context, id ID, version domain.AggregateVersion) (T, error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	var zero T
	loadedAgg, exists := repo.aggregatesIndex[id]
	if !exists {
		return zero, domain.NewNotFoundError(id)
	}

	versionedAgg, ok := any(loadedAgg).(domain.VersionedAggregate[ID])
	if !ok {
		return zero, domain.NewNotFoundError(id)
	}

	if versionedAgg.AggregateVersion() < version {
		return zero, domain.NewNotFoundError(id)
	}

	return loadedAgg, nil
}
