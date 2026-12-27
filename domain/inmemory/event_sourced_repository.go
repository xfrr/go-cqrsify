package inmemory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/xfrr/go-cqrsify/domain"
)

var (
	_ domain.EventSourcedRepository[domain.EventSourcedAggregate[string], string]           = (*EventSourcedAggregateRepository[string])(nil)
	_ domain.SearchableEventSourcedRepository[domain.EventSourcedAggregate[string], string] = (*EventSourcedAggregateRepository[string])(nil)
)

var (
	ErrInvalidAggregateEventID = errors.New("invalid aggregate event id")
)

type eventSourcedAggregateDTO[ID comparable] struct {
	id      ID
	name    string
	version int
	events  []domain.Event
}

type EventSourcedAggregateRepository[ID comparable] struct {
	mu sync.RWMutex

	dtosIndex map[ID]*eventSourcedAggregateDTO[ID]
	events    []domain.Event
}

func NewEventSourcedAggregateRepository[ID comparable]() *EventSourcedAggregateRepository[ID] {
	return &EventSourcedAggregateRepository[ID]{
		mu:        sync.RWMutex{},
		dtosIndex: make(map[ID]*eventSourcedAggregateDTO[ID]),
		events:    make([]domain.Event, 0),
	}
}

func (repo *EventSourcedAggregateRepository[ID]) Exists(_ context.Context, agg domain.EventSourcedAggregate[ID]) (bool, error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	_, ok := repo.dtosIndex[agg.AggregateID()]
	return ok, nil
}

func (repo *EventSourcedAggregateRepository[ID]) ExistsVersion(_ context.Context, agg domain.EventSourcedAggregate[ID], version domain.AggregateVersion) (bool, error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	dto, ok := repo.dtosIndex[agg.AggregateID()]
	if !ok {
		return false, nil
	}

	return dto.version >= int(version), nil
}

func (repo *EventSourcedAggregateRepository[ID]) Load(_ context.Context, agg domain.EventSourcedAggregate[ID]) error {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	dto, ok := repo.dtosIndex[agg.AggregateID()]
	if !ok {
		return domain.NewNotFoundError(agg.AggregateID())
	}

	return domain.RestoreAggregateFromHistory(agg, dto.events)
}

func (repo *EventSourcedAggregateRepository[ID]) LoadVersion(_ context.Context, agg domain.EventSourcedAggregate[ID], version domain.AggregateVersion) error {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	dto, ok := repo.dtosIndex[agg.AggregateID()]
	if !ok {
		return domain.NewNotFoundError(agg.AggregateID())
	}

	if dto.version < int(version) {
		return domain.NewNotFoundError(agg.AggregateID())
	}

	return domain.RestoreAggregateFromHistory(agg, filterEventsUpToVersion(version, dto.events))
}

func (repo *EventSourcedAggregateRepository[ID]) Save(ctx context.Context, agg domain.EventSourcedAggregate[ID]) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	repo.mu.Lock()
	defer repo.mu.Unlock()

	return repo.saveEvents(agg)
}

func (repo *EventSourcedAggregateRepository[ID]) saveEvents(agg domain.EventSourcedAggregate[ID]) error {
	if agg == nil {
		return domain.ErrNilAggregate
	}

	dto, ok := repo.dtosIndex[agg.AggregateID()]
	if !ok {
		dto = &eventSourcedAggregateDTO[ID]{
			id:      agg.AggregateID(),
			name:    agg.AggregateName(),
			version: 0,
			events:  make([]domain.Event, 0),
		}
	}

	events := agg.AggregateEvents()
	if len(events) > 0 || !ok {
		if int(agg.AggregateVersion()) != dto.version {
			return fmt.Errorf("%w: expected version %d, got %d", domain.ErrConcurrencyConflict, dto.version, agg.AggregateVersion())
		}
	}

	expectedVersion := domain.AggregateVersion(dto.version)
	for _, evt := range events {
		expectedVersion++
		if evt == nil || evt.AggregateRef() == nil || evt.AggregateRef().Version() != expectedVersion {
			return fmt.Errorf("%w: expected event version %d", domain.ErrConcurrencyConflict, expectedVersion)
		}
	}

	// copy the aggregate events
	eventsCopy := make([]domain.Event, len(events))
	copy(eventsCopy, events)
	if c, isCommitter := agg.(domain.EventCommitter); isCommitter {
		c.CommitEvents()
	}

	// update the aggregate version
	dto.version += len(eventsCopy)

	// append the events to the aggregate
	dto.events = append(dto.events, eventsCopy...)
	repo.dtosIndex[agg.AggregateID()] = dto

	// append the events to the repository
	repo.events = append(repo.events, eventsCopy...)

	return nil
}

func (repo *EventSourcedAggregateRepository[ID]) Search(_ context.Context, criteria *domain.SearchCriteriaOptions[ID]) ([]domain.EventSourcedAggregate[ID], error) {
	repo.mu.RLock()
	defer repo.mu.RUnlock()

	events := repo.events
	if len(events) == 0 {
		return nil, nil
	}

	if criteria == nil || criteria.IsEmpty() {
		return getAggregates[ID](events)
	}

	events = filterEventsByAggregateIDs(criteria.AggregateIDs(), events)
	events = filterEventsByAggregateNames(criteria.AggregateNames(), events)
	aggregates, err := getAggregates[ID](events)
	if err != nil {
		return nil, err
	}
	return filterAggregatesByVersions(criteria.AggregateVersions(), aggregates), nil
}

func (repo *EventSourcedAggregateRepository[ID]) Delete(_ context.Context, agg domain.EventSourcedAggregate[ID]) error {
	repo.mu.Lock()
	defer repo.mu.Unlock()

	repo.deleteAggregate(agg.AggregateID())
	return nil
}

func (repo *EventSourcedAggregateRepository[ID]) deleteAggregate(aggID ID) {
	repo.events = slices.DeleteFunc(repo.events, func(event domain.Event) bool {
		ref := event.AggregateRef()
		return ref != nil && ref.ID() == any(aggID)
	})

	delete(repo.dtosIndex, aggID)
}

func getAggregates[ID comparable](events []domain.Event) ([]domain.EventSourcedAggregate[ID], error) {
	var (
		aggregates     = make([]domain.EventSourcedAggregate[ID], 0)
		aggregateIndex = make(map[ID]domain.EventSourcedAggregate[ID])
	)

	for _, event := range events {
		aggregateRef := event.AggregateRef()
		aggregateID, ok := aggregateRef.ID().(ID)
		if !ok {
			return nil, ErrInvalidAggregateEventID
		}

		agg, ok := aggregateIndex[aggregateID]
		if !ok {
			agg = domain.NewAggregate(aggregateID, aggregateRef.Name())
		}

		err := domain.RestoreAggregateFromHistory(agg, []domain.Event{event})
		if err != nil {
			return nil, err
		}

		aggregateIndex[aggregateID] = agg
	}

	for _, agg := range aggregateIndex {
		aggregates = append(aggregates, agg)
	}

	return aggregates, nil
}
