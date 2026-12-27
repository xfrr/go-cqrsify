package domain

import "slices"

type SearchCriteriaOptions[ID comparable] struct {
	aggregateIDs      []ID
	aggregateNames    []string
	aggregateVersions []AggregateVersion
}

func (sc *SearchCriteriaOptions[ID]) AggregateIDs() []ID {
	return sc.aggregateIDs
}

func (sc *SearchCriteriaOptions[ID]) AggregateNames() []string {
	return sc.aggregateNames
}

func (sc *SearchCriteriaOptions[ID]) AggregateVersions() []AggregateVersion {
	return sc.aggregateVersions
}

func (sc *SearchCriteriaOptions[ID]) IsEmpty() bool {
	if sc == nil {
		return true
	}
	return len(sc.aggregateIDs) == 0 &&
		len(sc.aggregateNames) == 0 &&
		len(sc.aggregateVersions) == 0
}

// WithSearchAggregateIDs returns a search option that sets the aggregate ids to the search criteria.
func (sc *SearchCriteriaOptions[ID]) WithSearchAggregateIDs(ids ...ID) *SearchCriteriaOptions[ID] {
	sc.aggregateIDs = ids
	return sc
}

// WithSearchAggregateNames returns a search option that sets the aggregate names to the search criteria.
func (sc *SearchCriteriaOptions[ID]) WithSearchAggregateNames(names ...string) *SearchCriteriaOptions[ID] {
	sc.aggregateNames = names
	return sc
}

// WithSearchAggregateVersions returns a search option that sets the aggregate versions to the search criteria.
func (sc *SearchCriteriaOptions[ID]) WithSearchAggregateVersions(versions ...AggregateVersion) *SearchCriteriaOptions[ID] {
	sc.aggregateVersions = versions
	return sc
}

// Matches checks if the given aggregate matches the search criteria.
func (sc *SearchCriteriaOptions[ID]) Matches(agg Aggregate[ID]) bool {
	if sc.IsEmpty() {
		return true
	}

	if len(sc.aggregateIDs) > 0 && !slices.Contains(sc.aggregateIDs, agg.AggregateID()) {
		return false
	}

	if len(sc.aggregateNames) > 0 && !slices.Contains(sc.aggregateNames, agg.AggregateName()) {
		return false
	}

	if versionedAggregate, ok := agg.(VersionedAggregate[ID]); ok {
		if len(sc.aggregateVersions) > 0 && !slices.Contains(sc.aggregateVersions, versionedAggregate.AggregateVersion()) {
			return false
		}
	}

	return true
}

func SearchCriteria[ID comparable]() *SearchCriteriaOptions[ID] {
	return &SearchCriteriaOptions[ID]{
		aggregateIDs:      make([]ID, 0),
		aggregateNames:    make([]string, 0),
		aggregateVersions: make([]AggregateVersion, 0),
	}
}
