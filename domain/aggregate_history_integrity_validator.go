package domain

import (
	"errors"
	"fmt"
)

type HistoryIntegrityError struct {
	desc          string
	cause         error
	EventIndex    int
	ExpectedValue any
	ActualValue   any
	ErrorType     string // "ID_MISMATCH", "TYPE_MISMATCH", "VERSION_MISMATCH"
}

func (e *HistoryIntegrityError) WithDetails(eventIndex int, expected, actual any, errorType string) *HistoryIntegrityError {
	e.EventIndex = eventIndex
	e.ExpectedValue = expected
	e.ActualValue = actual
	e.ErrorType = errorType
	return e
}

func (e *HistoryIntegrityError) Unwrap() error {
	return e.cause
}

func (e *HistoryIntegrityError) withCause(cause error) *HistoryIntegrityError {
	e.cause = cause
	return e
}

func (e *HistoryIntegrityError) Error() string {
	return "history integrity error. " + e.desc + fmt.Sprintf(" (event index: %d, expected: %v, actual: %v, type: %s)",
		e.EventIndex, e.ExpectedValue, e.ActualValue, e.ErrorType)
}

func NewHistoryIntegrityError(desc string) *HistoryIntegrityError {
	return &HistoryIntegrityError{desc: desc}
}

var (
	ErrEmptyEventHistory     = errors.New("event history cannot be empty")
	ErrNilAggregate          = errors.New("aggregate cannot be nil")
	ErrAggregateIDMismatch   = NewHistoryIntegrityError("event has different aggregate ID")
	ErrAggregateNameMismatch = NewHistoryIntegrityError("event has different aggregate name")
)

// VerifyHistoryIntegrity verifies the integrity of the given event history against the given Aggregate.
// It performs the following checks:
//   - All events belong to the same aggregate (ID and name)
//   - Event versions are sequential and start from the aggregate's uncommitted version + 1
//   - No events are nil
//
// Returns a HistoryIntegrityError if any integrity check fails, nil otherwise.
func VerifyHistoryIntegrity[ID comparable](agg EventSourcedAggregate[ID], history History) error {
	// Input validation
	if agg == nil {
		return ErrNilAggregate
	}

	if len(history) == 0 {
		return ErrEmptyEventHistory
	}

	aggregateID := agg.AggregateID()
	aggregateName := agg.AggregateName()
	baseVersion := UncommittedAggregateVersion(agg)

	for i, evt := range history {
		// Check for nil events
		if evt == nil {
			return NewHistoryIntegrityError(fmt.Sprintf("event at index %d is nil", i)).
				WithDetails(i, nil, evt, "NIL_EVENT")
		}

		eventRef := evt.AggregateRef()
		if eventRef == nil {
			return NewHistoryIntegrityError(fmt.Sprintf("event at index %d has nil aggregate reference", i)).
				WithDetails(i, nil, eventRef, "NIL_EVENT_REF")
		}

		// Verify aggregate ID matches
		if eventRef.ID() != aggregateID {
			return NewHistoryIntegrityError(fmt.Sprintf("event at index %d has different aggregate ID: got %v, want %v",
				i, eventRef.ID(), aggregateID)).
				WithDetails(i, aggregateID, eventRef.ID(), "ID_MISMATCH").
				withCause(ErrAggregateIDMismatch)
		}

		// Verify aggregate type matches
		if eventRef.Name() != aggregateName {
			return NewHistoryIntegrityError(fmt.Sprintf("event at index %d has different aggregate type: got %q, want %q",
				i, eventRef.Name(), aggregateName)).
				WithDetails(i, aggregateName, eventRef.Name(), "TYPE_MISMATCH").
				withCause(ErrAggregateNameMismatch)
		}

		// Verify version is sequential
		expectedVersion := baseVersion + AggregateVersion(i) + 1
		actualVersion := eventRef.Version()
		if actualVersion != expectedVersion {
			return NewHistoryIntegrityError(fmt.Sprintf("event at index %d has unexpected version: got %d, want %d",
				i, actualVersion, expectedVersion)).
				WithDetails(i, expectedVersion, actualVersion, "VERSION_MISMATCH")
		}
	}

	return nil
}
