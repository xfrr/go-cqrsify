package saga

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xfrr/go-cqrsify/pkg/retry"
)

// Status of a saga or step.
type Status string

const (
	StatusPending           Status = "PENDING"
	StatusRunning           Status = "RUNNING"
	StatusFailed            Status = "FAILED"
	StatusCompensating      Status = "COMPENSATING"
	StatusCompensateSuccess Status = "COMPENSATE_SUCCESS"
	StatusCompensateFailed  Status = "COMPENSATE_FAILED"
	StatusCompleted         Status = "COMPLETED"
	StatusCancelled         Status = "CANCELLED"
)

var (
	ErrAlreadyTerminal              = errors.New("saga is already in a terminal state")
	ErrConflict                     = errors.New("concurrent modification detected")
	ErrLocked                       = errors.New("resource is locked by another worker")
	ErrNotFound                     = errors.New("not found")
	ErrInvalidDefinition            = errors.New("invalid saga definition")
	ErrCompensationDeadlineExceeded = errors.New("compensation deadline exceeded")
	ErrDefinitionVersionMismatch    = errors.New("saga definition version mismatch")
)

type StepAction func(ctx context.Context, ex *Execution) error
type StepCompensation func(ctx context.Context, ex *Execution) error

type Step struct {
	Name                      string
	Action                    StepAction
	Compensate                StepCompensation        // optional
	Timeout                   time.Duration           // optional per-step action timeout (also fallback for compensation)
	CompensationTimeout       time.Duration           // optional per-step compensation timeout; falls back to Timeout
	IdempotencyFn             func(*Execution) string // optional idempotency key for action
	CompensationIdempotencyFn func(*Execution) string // optional idempotency key for compensation
	RetryOptions              retry.Options           // optional; uses coordinator defaults if zero-valued
	CompensationRetryOptions  retry.Options           // optional; uses coordinator defaults if zero-valued
}

type Definition struct {
	Name    string
	Version int // optional definition version for safe evolution (0 = unversioned)
	Steps   []Step
}

// Validate checks that the saga definition is structurally valid.
func (d *Definition) Validate() error {
	if d == nil {
		return ErrNilDefinition
	}
	if strings.TrimSpace(d.Name) == "" {
		return fmt.Errorf("%w: definition name is empty", ErrInvalidDefinition)
	}
	if len(d.Steps) == 0 {
		return fmt.Errorf("%w: definition %q has no steps", ErrInvalidDefinition, d.Name)
	}

	seen := make(map[string]struct{}, len(d.Steps))
	for i, step := range d.Steps {
		if strings.TrimSpace(step.Name) == "" {
			return fmt.Errorf("%w: step at index %d has an empty name", ErrInvalidDefinition, i)
		}
		if _, dup := seen[step.Name]; dup {
			return fmt.Errorf("%w: duplicate step name %q", ErrInvalidDefinition, step.Name)
		}
		seen[step.Name] = struct{}{}
		if step.Action == nil {
			return fmt.Errorf("%w: step %q has nil Action", ErrInvalidDefinition, step.Name)
		}
	}
	return nil
}

type StepState struct {
	Index               int
	Name                string
	Status              Status
	Attempt             int
	CompensationAttempt int
	LastIdempotencyKey  string
	StartedAt           time.Time
	FinishedAt          time.Time
	ErrorMsg            string
	// TODO: use generics instead of map[string]any
	Data map[string]any // step-scoped stored values (serialized by Store)
}

type Instance struct {
	ID                string
	Name              string
	DefinitionVersion int
	Input             map[string]any
	State             json.RawMessage // optional serialized shared saga state (used by TypedCoordinator[T])
	Status            Status
	CreatedAt         time.Time
	UpdatedAt         time.Time
	Current           int // index of next step to run, 0..len(Steps)
	Revision          int // optimistic concurrency control
	FailureReason     string
	Steps             []StepState
	Metadata          map[string]string
}

func (si *Instance) IncrementRevision() { si.Revision++ }

func (si *Instance) Terminal() bool {
	switch si.Status {
	case StatusCompleted, StatusFailed, StatusCancelled, StatusCompensateSuccess, StatusCompensateFailed:
		return true
	case StatusCompensating, StatusPending, StatusRunning:
		return false
	default:
		return false
	}
}
