package saga

import (
	"context"
)

type contextKeySagaID struct{}
type contextKeyStepIndex struct{}
type contextKeyStepName struct{}
type contextKeyStepAttempt struct{}

type Execution struct {
	SagaID    string
	Def       *Definition
	Instance  *Instance
	StepIndex int
	StepData  map[string]any
}

// Get returns a value from the current step's data map.
func (e *Execution) Get(key string) (any, bool) {
	if e.StepData == nil {
		return nil, false
	}
	v, ok := e.StepData[key]
	return v, ok
}

// Set stores a value in the current step's data map.
func (e *Execution) Set(key string, v any) {
	if e.StepData == nil {
		e.StepData = map[string]any{}
	}
	e.StepData[key] = v
}

// StepDataByName returns the stored data map of any step in the saga instance by step name.
func (e *Execution) StepDataByName(stepName string) (map[string]any, bool) {
	if e.Instance == nil {
		return nil, false
	}
	for i := range e.Instance.Steps {
		if e.Instance.Steps[i].Name == stepName {
			return e.Instance.Steps[i].Data, true
		}
	}
	return nil, false
}

// GetStepValue reads a single key from a named step's data map.
func (e *Execution) GetStepValue(stepName, key string) (any, bool) {
	data, ok := e.StepDataByName(stepName)
	if !ok || data == nil {
		return nil, false
	}
	v, exists := data[key]
	return v, exists
}

// GetAs reads a typed value from the current step's data map.
func GetAs[T any](e *Execution, key string) (T, bool) {
	var zero T
	if e == nil {
		return zero, false
	}
	v, ok := e.Get(key)
	if !ok {
		return zero, false
	}
	typed, ok := v.(T)
	return typed, ok
}

// GetInputAs reads a typed value from the saga instance's Input map.
func GetInputAs[T any](e *Execution, key string) (T, bool) {
	var zero T
	if e == nil || e.Instance == nil || e.Instance.Input == nil {
		return zero, false
	}
	v, ok := e.Instance.Input[key]
	if !ok {
		return zero, false
	}
	typed, ok := v.(T)
	return typed, ok
}

// GetStepValueAs reads a typed value from a previous (or named) step's data map.
func GetStepValueAs[T any](e *Execution, stepName, key string) (T, bool) {
	var zero T
	if e == nil {
		return zero, false
	}
	v, ok := e.GetStepValue(stepName, key)
	if !ok {
		return zero, false
	}
	typed, ok := v.(T)
	return typed, ok
}

// IdempotencyKey computes the idempotency token for the current step action if defined.
func (e *Execution) IdempotencyKey() string {
	step := e.Def.Steps[e.StepIndex]
	if step.IdempotencyFn == nil {
		return ""
	}
	return step.IdempotencyFn(e)
}

// CompensationIdempotencyKey computes the idempotency token for the current step compensation.
// If CompensationIdempotencyFn is not set, it derives a distinct key from IdempotencyFn
// (suffixed with ":compensate") to avoid colliding with the forward action key.
func (e *Execution) CompensationIdempotencyKey() string {
	step := e.Def.Steps[e.StepIndex]
	if step.CompensationIdempotencyFn != nil {
		return step.CompensationIdempotencyFn(e)
	}
	if step.IdempotencyFn != nil {
		key := step.IdempotencyFn(e)
		if key != "" {
			return key + ":compensate"
		}
	}
	return ""
}

// WithStepContext enriches ctx with step execution metadata (saga ID, step index, step name, attempt).
func (e *Execution) WithStepContext(ctx context.Context) context.Context {
	return e.withContext(ctx, e.Instance.Steps[e.StepIndex].Attempt)
}

// WithCompensationContext enriches ctx with step compensation metadata (using CompensationAttempt).
func (e *Execution) WithCompensationContext(ctx context.Context) context.Context {
	return e.withContext(ctx, e.Instance.Steps[e.StepIndex].CompensationAttempt)
}

func (e *Execution) withContext(ctx context.Context, attempt int) context.Context {
	ctx = context.WithValue(ctx, contextKeySagaID{}, e.SagaID)
	ctx = context.WithValue(ctx, contextKeyStepIndex{}, e.StepIndex)
	ctx = context.WithValue(ctx, contextKeyStepName{}, e.Def.Steps[e.StepIndex].Name)
	ctx = context.WithValue(ctx, contextKeyStepAttempt{}, attempt)
	return ctx
}

func SagaIDFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(contextKeySagaID{}).(string)
	return v, ok
}

func StepIndexFromContext(ctx context.Context) (int, bool) {
	v, ok := ctx.Value(contextKeyStepIndex{}).(int)
	return v, ok
}

func StepNameFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(contextKeyStepName{}).(string)
	return v, ok
}

func StepAttemptFromContext(ctx context.Context) (int, bool) {
	v, ok := ctx.Value(contextKeyStepAttempt{}).(int)
	return v, ok
}
