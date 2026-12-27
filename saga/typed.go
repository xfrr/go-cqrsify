package saga

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/retry"
)

// TypedExecution wraps Execution with strongly-typed shared saga state T.
// Mutations to State are persisted atomically when the step (or compensation) succeeds.
type TypedExecution[T any] struct {
	*Execution
	State *T
}

// TypedStepAction is a strongly-typed step action operating on shared state T.
type TypedStepAction[T any] func(ctx context.Context, ex *TypedExecution[T]) error

// TypedStepCompensation is a strongly-typed step compensation operating on shared state T.
type TypedStepCompensation[T any] func(ctx context.Context, ex *TypedExecution[T]) error

// TypedIdempotencyFn computes an idempotency key from a strongly-typed execution.
type TypedIdempotencyFn[T any] func(ex *TypedExecution[T]) string

// TypedPredicate evaluates whether a conditional typed step should execute.
type TypedPredicate[T any] func(ex *TypedExecution[T]) bool

// TypedDefinition wraps a validated *Definition associated with state type T.
type TypedDefinition[T any] struct {
	def *Definition
}

func (d *TypedDefinition[T]) Name() string            { return d.def.Name }
func (d *TypedDefinition[T]) Version() int            { return d.def.Version }
func (d *TypedDefinition[T]) Definition() *Definition { return d.def }

// TypedBuilder constructs a validated TypedDefinition[T] using a fluent API.
type TypedBuilder[T any] struct {
	name    string
	version int
	steps   []Step
}

// NewBuilder creates a fluent builder for a strongly-typed saga with shared state T.
func NewBuilder[T any](name string) *TypedBuilder[T] {
	return &TypedBuilder[T]{name: name}
}

// Version sets the definition version for safe evolution across deployments.
func (b *TypedBuilder[T]) Version(v int) *TypedBuilder[T] {
	b.version = v
	return b
}

// Step adds a new typed step to the saga definition and returns a step configurator.
func (b *TypedBuilder[T]) Step(name string, action TypedStepAction[T]) *TypedStepBuilder[T] {
	var wrappedAction StepAction
	if action != nil {
		wrappedAction = wrapTypedAction(action)
	}
	b.steps = append(b.steps, Step{
		Name:   name,
		Action: wrappedAction,
	})
	return &TypedStepBuilder[T]{
		parent: b,
		idx:    len(b.steps) - 1,
	}
}

// Build validates and returns the TypedDefinition[T].
func (b *TypedBuilder[T]) Build() (*TypedDefinition[T], error) {
	def := &Definition{
		Name:    b.name,
		Version: b.version,
		Steps:   append([]Step(nil), b.steps...),
	}
	if err := def.Validate(); err != nil {
		return nil, err
	}
	return &TypedDefinition[T]{def: def}, nil
}

// TypedStepBuilder configures options on a single step in a TypedBuilder[T].
type TypedStepBuilder[T any] struct {
	parent *TypedBuilder[T]
	idx    int
}

func (sb *TypedStepBuilder[T]) step() *Step { return &sb.parent.steps[sb.idx] }

// Compensate attaches a typed compensation function to the step.
func (sb *TypedStepBuilder[T]) Compensate(fn TypedStepCompensation[T]) *TypedStepBuilder[T] {
	if fn != nil {
		sb.step().Compensate = wrapTypedCompensation(fn)
	}
	return sb
}

// Timeout sets the per-attempt action timeout (and default compensation timeout).
func (sb *TypedStepBuilder[T]) Timeout(d time.Duration) *TypedStepBuilder[T] {
	sb.step().Timeout = d
	return sb
}

// CompensationTimeout sets a dedicated per-attempt timeout for compensation.
func (sb *TypedStepBuilder[T]) CompensationTimeout(d time.Duration) *TypedStepBuilder[T] {
	sb.step().CompensationTimeout = d
	return sb
}

// IdempotencyKey sets the idempotency key generator for the forward action.
func (sb *TypedStepBuilder[T]) IdempotencyKey(fn TypedIdempotencyFn[T]) *TypedStepBuilder[T] {
	if fn != nil {
		sb.step().IdempotencyFn = wrapTypedIdempotency(fn)
	}
	return sb
}

// CompensationIdempotencyKey sets a dedicated idempotency key generator for compensation.
func (sb *TypedStepBuilder[T]) CompensationIdempotencyKey(fn TypedIdempotencyFn[T]) *TypedStepBuilder[T] {
	if fn != nil {
		sb.step().CompensationIdempotencyFn = wrapTypedIdempotency(fn)
	}
	return sb
}

// Retry sets custom retry options for the forward action.
func (sb *TypedStepBuilder[T]) Retry(opts retry.Options) *TypedStepBuilder[T] {
	sb.step().RetryOptions = opts
	return sb
}

// CompensationRetry sets custom retry options for compensation.
func (sb *TypedStepBuilder[T]) CompensationRetry(opts retry.Options) *TypedStepBuilder[T] {
	sb.step().CompensationRetryOptions = opts
	return sb
}

// When attaches a typed predicate; if it returns false, the step is marked StatusSkipped.
func (sb *TypedStepBuilder[T]) When(pred TypedPredicate[T]) *TypedStepBuilder[T] {
	if pred != nil {
		sb.step().When = func(ex *Execution) bool {
			var state T
			_ = unmarshalState(ex.Instance.State, &state)
			return pred(&TypedExecution[T]{Execution: ex, State: &state})
		}
	}
	return sb
}

// Pivot marks the step as a point of no return (no compensation if later steps fail).
func (sb *TypedStepBuilder[T]) Pivot() *TypedStepBuilder[T] {
	sb.step().Pivot = true
	return sb
}

// Done returns to the parent TypedBuilder[T].
func (sb *TypedStepBuilder[T]) Done() *TypedBuilder[T] { return sb.parent }

// Step is a convenience shortcut to start configuring the next step without calling Done().
func (sb *TypedStepBuilder[T]) Step(name string, action TypedStepAction[T]) *TypedStepBuilder[T] {
	return sb.parent.Step(name, action)
}

// Build is a convenience shortcut to validate and build the TypedDefinition[T].
func (sb *TypedStepBuilder[T]) Build() (*TypedDefinition[T], error) {
	return sb.parent.Build()
}

// TypedCoordinator executes strongly-typed sagas backed by Coordinator.
type TypedCoordinator[T any] struct {
	coord *Coordinator
}

// NewTypedCoordinator creates a TypedCoordinator[T] for a TypedDefinition[T].
func NewTypedCoordinator[T any](
	def *TypedDefinition[T],
	store Store,
	locker lock.Locker,
	cfg CoordinatorConfig,
) *TypedCoordinator[T] {
	var rawDef *Definition
	if def != nil {
		rawDef = def.def
	}
	return &TypedCoordinator[T]{
		coord: NewCoordinator(rawDef, store, locker, cfg),
	}
}

// Coordinator returns the underlying untyped *Coordinator (e.g., for use with Runner).
func (tc *TypedCoordinator[T]) Coordinator() *Coordinator { return tc.coord }

// Start creates a new saga instance initialized with initialState.
func (tc *TypedCoordinator[T]) Start(ctx context.Context, initialState T, metadata map[string]string) (string, error) {
	raw, err := json.Marshal(initialState)
	if err != nil {
		return "", fmt.Errorf("marshal initial saga state: %w", err)
	}
	return tc.coord.StartWithState(ctx, raw, nil, metadata)
}

// StartAndRun creates a new saga instance with initialState and immediately runs it.
func (tc *TypedCoordinator[T]) StartAndRun(ctx context.Context, initialState T, metadata map[string]string) (string, error) {
	id, err := tc.Start(ctx, initialState, metadata)
	if err != nil {
		return "", err
	}
	return id, tc.coord.Run(ctx, id)
}

func (tc *TypedCoordinator[T]) Run(ctx context.Context, sagaID string) error {
	return tc.coord.Run(ctx, sagaID)
}

func (tc *TypedCoordinator[T]) Cancel(ctx context.Context, sagaID string) error {
	return tc.coord.Cancel(ctx, sagaID)
}

func (tc *TypedCoordinator[T]) RetryCompensation(ctx context.Context, sagaID string) error {
	return tc.coord.RetryCompensation(ctx, sagaID)
}

func (tc *TypedCoordinator[T]) Resume(ctx context.Context, sagaID, stepName string, outputs map[string]any) error {
	return tc.coord.Resume(ctx, sagaID, stepName, outputs)
}

func (tc *TypedCoordinator[T]) ResumeAndRun(ctx context.Context, sagaID, stepName string, outputs map[string]any) error {
	return tc.coord.ResumeAndRun(ctx, sagaID, stepName, outputs)
}

func (tc *TypedCoordinator[T]) FailStep(ctx context.Context, sagaID, stepName string, reason error) error {
	return tc.coord.FailStep(ctx, sagaID, stepName, reason)
}

// Get loads the saga instance and unmarshals its strongly-typed state T.
func (tc *TypedCoordinator[T]) Get(ctx context.Context, sagaID string) (*Instance, T, error) {
	var state T
	inst, err := tc.coord.Get(ctx, sagaID)
	if err != nil {
		return nil, state, err
	}
	if err := unmarshalState(inst.State, &state); err != nil {
		return inst, state, err
	}
	return inst, state, nil
}

func wrapTypedAction[T any](fn TypedStepAction[T]) StepAction {
	return func(ctx context.Context, ex *Execution) error {
		var state T
		if err := unmarshalState(ex.Instance.State, &state); err != nil {
			return err
		}
		tex := &TypedExecution[T]{Execution: ex, State: &state}
		if err := fn(ctx, tex); err != nil {
			return err
		}
		raw, err := json.Marshal(state)
		if err != nil {
			return fmt.Errorf("marshal saga state after step %q: %w", ex.Def.Steps[ex.StepIndex].Name, err)
		}
		ex.Instance.State = raw
		return nil
	}
}

func wrapTypedCompensation[T any](fn TypedStepCompensation[T]) StepCompensation {
	return func(ctx context.Context, ex *Execution) error {
		var state T
		if err := unmarshalState(ex.Instance.State, &state); err != nil {
			return err
		}
		tex := &TypedExecution[T]{Execution: ex, State: &state}
		if err := fn(ctx, tex); err != nil {
			return err
		}
		raw, err := json.Marshal(state)
		if err != nil {
			return fmt.Errorf("marshal saga state after compensating step %q: %w", ex.Def.Steps[ex.StepIndex].Name, err)
		}
		ex.Instance.State = raw
		return nil
	}
}

func wrapTypedIdempotency[T any](fn TypedIdempotencyFn[T]) func(*Execution) string {
	return func(ex *Execution) string {
		var state T
		_ = unmarshalState(ex.Instance.State, &state)
		return fn(&TypedExecution[T]{Execution: ex, State: &state})
	}
}

func unmarshalState[T any](raw json.RawMessage, dst *T) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("unmarshal saga state: %w", err)
	}
	return nil
}

// DefinitionBuilder provides a fluent API for building untyped *Definition instances.
type DefinitionBuilder struct {
	name    string
	version int
	steps   []Step
}

// NewDefinitionBuilder creates a fluent builder for an untyped *Definition.
func NewDefinitionBuilder(name string) *DefinitionBuilder {
	return &DefinitionBuilder{name: name}
}

func (b *DefinitionBuilder) Version(v int) *DefinitionBuilder {
	b.version = v
	return b
}

func (b *DefinitionBuilder) Step(step Step) *DefinitionBuilder {
	b.steps = append(b.steps, step)
	return b
}

func (b *DefinitionBuilder) Build() (*Definition, error) {
	def := &Definition{
		Name:    b.name,
		Version: b.version,
		Steps:   append([]Step(nil), b.steps...),
	}
	if err := def.Validate(); err != nil {
		return nil, err
	}
	return def, nil
}
