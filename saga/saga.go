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
	StatusWaiting           Status = "WAITING"
	StatusSkipped           Status = "SKIPPED"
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
	ErrStepSuspended                = errors.New("saga step suspended waiting for external signal")
	ErrNotWaiting                   = errors.New("saga is not waiting for a signal")
	ErrStepNotFound                 = errors.New("saga step does not match waiting step")
	ErrWaitTimeoutExceeded          = errors.New("saga wait deadline exceeded")
	ErrPivotReached                 = errors.New("saga has passed a pivot step and cannot be cancelled")
)

// SuspendError is returned by a StepAction (via WaitForSignal) to pause the saga
// in StatusWaiting and release the lock until Resume or FailStep is called.
type SuspendError struct {
	CorrelationKey string
	Timeout        time.Duration
}

func (e SuspendError) Error() string {
	if e.CorrelationKey != "" {
		return fmt.Sprintf("%s (correlation_key=%s)", ErrStepSuspended.Error(), e.CorrelationKey)
	}
	return ErrStepSuspended.Error()
}

func (e SuspendError) Unwrap() error { return ErrStepSuspended }

// WaitForSignal suspends the current step until Resume or FailStep is invoked for this saga.
// If timeout > 0, the step fails with ErrWaitTimeoutExceeded if not resumed in time.
func WaitForSignal(correlationKey string, timeout time.Duration) error {
	return SuspendError{
		CorrelationKey: correlationKey,
		Timeout:        timeout,
	}
}

type StepAction func(ctx context.Context, ex *Execution) error
type StepCompensation func(ctx context.Context, ex *Execution) error

type Step struct {
	Name                      string
	Action                    StepAction
	Compensate                StepCompensation        // optional
	When                      func(*Execution) bool   // optional predicate; if false, step is marked StatusSkipped
	Pivot                     bool                    // if true, once completed, later failures do not trigger compensation
	Parallel                  []Step                  // optional fan-out/fan-in sub-steps executed concurrently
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
		if err := validateStep(step, i, seen); err != nil {
			return err
		}
	}
	return nil
}

func validateStep(step Step, idx int, seen map[string]struct{}) error {
	if strings.TrimSpace(step.Name) == "" {
		return fmt.Errorf("%w: step at index %d has an empty name", ErrInvalidDefinition, idx)
	}
	if _, dup := seen[step.Name]; dup {
		return fmt.Errorf("%w: duplicate step name %q", ErrInvalidDefinition, step.Name)
	}
	seen[step.Name] = struct{}{}

	if len(step.Parallel) > 0 {
		if step.Action != nil {
			return fmt.Errorf("%w: parallel step %q must not also set Action", ErrInvalidDefinition, step.Name)
		}
		subSeen := make(map[string]struct{}, len(step.Parallel))
		for j, sub := range step.Parallel {
			if len(sub.Parallel) > 0 {
				return fmt.Errorf("%w: nested parallel steps are not supported in %q", ErrInvalidDefinition, step.Name)
			}
			if err := validateStep(sub, j, subSeen); err != nil {
				return err
			}
		}
		return nil
	}

	if step.Action == nil {
		return fmt.Errorf("%w: step %q has nil Action", ErrInvalidDefinition, step.Name)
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
	Data                map[string]any // step-scoped stored values (serialized by Store)
}

type Instance struct {
	ID                 string
	Name               string
	DefinitionVersion  int
	Input              map[string]any
	State              json.RawMessage // optional serialized shared saga state (used by TypedCoordinator[T])
	Status             Status
	CreatedAt          time.Time
	UpdatedAt          time.Time
	NextRetryAt        time.Time // non-zero when StatusWaiting for a deferred retry
	WaitCorrelationKey string    // optional correlation key when StatusWaiting for external signal
	WaitDeadline       time.Time // optional deadline when StatusWaiting for external signal
	Current            int       // index of next step to run, 0..len(Steps)
	Revision           int       // optimistic concurrency control
	FailureReason      string
	Steps              []StepState
	Metadata           map[string]string
}

func (si *Instance) IncrementRevision() { si.Revision++ }

func (si *Instance) Terminal() bool {
	switch si.Status {
	case StatusCompleted, StatusFailed, StatusCancelled, StatusCompensateSuccess, StatusCompensateFailed:
		return true
	case StatusCompensating, StatusPending, StatusRunning, StatusWaiting:
		return false
	default:
		return false
	}
}
