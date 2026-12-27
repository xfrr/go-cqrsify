package inmemory

import (
	"slices"

	"github.com/xfrr/go-cqrsify/domain"
)

func filterEventsUpToVersion(version domain.AggregateVersion, events []domain.Event) []domain.Event {
	filtered := make([]domain.Event, 0)
	for _, ch := range events {
		aggregateRef := ch.AggregateRef()
		if aggregateRef.Version() <= version {
			filtered = append(filtered, ch)
		}
	}

	return filtered
}

func filterEventsByAggregateIDs[ID comparable](aggIDs []ID, events []domain.Event) []domain.Event {
	if len(aggIDs) == 0 {
		return events
	}

	filtered := make([]domain.Event, 0)
	for _, ev := range events {
		aggregateRef := ev.AggregateRef()

		aggID, ok := aggregateRef.ID().(ID)
		if ok && slices.Contains(aggIDs, aggID) {
			filtered = append(filtered, ev)
		}
	}

	return filtered
}

func filterEventsByAggregateNames(aggNames []string, events []domain.Event) []domain.Event {
	if len(aggNames) == 0 {
		return events
	}

	filtered := make([]domain.Event, 0)
	for _, ev := range events {
		aggregateRef := ev.AggregateRef()
		if slices.Contains(aggNames, aggregateRef.Name()) {
			filtered = append(filtered, ev)
		}
	}

	return filtered
}

func filterAggregatesByVersions[ID comparable](aggVersions []domain.AggregateVersion, aggregates []domain.EventSourcedAggregate[ID]) []domain.EventSourcedAggregate[ID] {
	if len(aggVersions) == 0 {
		return aggregates
	}

	filtered := make([]domain.EventSourcedAggregate[ID], 0, len(aggregates))
	for _, agg := range aggregates {
		if slices.Contains(aggVersions, agg.AggregateVersion()) {
			filtered = append(filtered, agg)
		}
	}

	return filtered
}
