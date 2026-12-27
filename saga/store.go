package saga

import (
	"context"
	"time"
)

// ListFilter specifies criteria for querying saga instances from a QueryStore.
type ListFilter struct {
	// Name filters by saga definition name if non-empty.
	Name string
	// Statuses filters by saga status if non-empty.
	Statuses []Status
	// UpdatedBefore filters instances with UpdatedAt <= UpdatedBefore if non-zero.
	UpdatedBefore time.Time
	// Limit caps the maximum number of returned instances (<= 0 means no limit).
	Limit int
	// Offset skips the first Offset matching instances (<= 0 means 0).
	Offset int
}

type Store interface {
	// Create a new instance; must fail if ID already exists.
	Create(ctx context.Context, s *Instance) error
	// Load instance by ID.
	Load(ctx context.Context, id string) (*Instance, error)
	// Save with optimistic lock on Revision (increment on success).
	Save(ctx context.Context, s *Instance) error
}

// QueryStore is an optional extension of Store that enables listing and
// automatic recovery of pending or stale saga instances.
type QueryStore interface {
	Store
	// List returns instances matching filter, ordered by UpdatedAt ascending (oldest first).
	List(ctx context.Context, filter ListFilter) ([]*Instance, error)
	// FindRecoverable returns saga instances that are eligible for execution or recovery:
	// - StatusPending instances (immediately eligible), and
	// - StatusRunning, StatusCompensating, StatusFailed, or StatusCancelled instances
	//   whose UpdatedAt is at or before staleBefore (or all of them if staleBefore is zero).
	// Results are ordered by UpdatedAt ascending and capped by limit (if > 0).
	FindRecoverable(ctx context.Context, name string, staleBefore time.Time, limit int) ([]*Instance, error)
}
