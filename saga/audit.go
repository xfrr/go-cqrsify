package saga

import (
	"context"
	"sync"
	"time"
)

// EventType identifies a lifecycle transition recorded in the saga audit trail.
type EventType string

const (
	EventSagaStarted               EventType = "SAGA_STARTED"
	EventSagaCompleted             EventType = "SAGA_COMPLETED"
	EventSagaFailed                EventType = "SAGA_FAILED"
	EventSagaWaiting               EventType = "SAGA_WAITING"
	EventSagaCompensating          EventType = "SAGA_COMPENSATING"
	EventSagaCompensatingFinished  EventType = "SAGA_COMPENSATING_FINISHED"
	EventStepStarted               EventType = "STEP_STARTED"
	EventStepSucceeded             EventType = "STEP_SUCCEEDED"
	EventStepFailed                EventType = "STEP_FAILED"
	EventStepSkipped               EventType = "STEP_SKIPPED"
	EventStepCompensationSucceeded EventType = "STEP_COMPENSATION_SUCCEEDED"
	EventStepCompensationFailed    EventType = "STEP_COMPENSATION_FAILED"
)

// AuditEvent is an immutable record of a saga or step lifecycle event.
// Payloads/inputs/state are intentionally excluded to prevent leaking sensitive data.
type AuditEvent struct {
	Timestamp  time.Time `json:"timestamp"`
	SagaID     string    `json:"sagaId"`
	SagaName   string    `json:"sagaName"`
	SagaStatus Status    `json:"sagaStatus"`
	Type       EventType `json:"type"`
	StepName   string    `json:"stepName,omitempty"`
	StepIndex  int       `json:"stepIndex,omitempty"`
	Attempt    int       `json:"attempt,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// AuditSink receives immutable saga lifecycle events for persistence, streaming, or inspection.
type AuditSink interface {
	Record(ctx context.Context, event AuditEvent)
}

// AuditSinkFunc adapts a plain function to AuditSink.
type AuditSinkFunc func(ctx context.Context, event AuditEvent)

func (f AuditSinkFunc) Record(ctx context.Context, event AuditEvent) { f(ctx, event) }

// InMemoryAuditLog is a thread-safe in-memory AuditSink useful for diagnostics and testing.
type InMemoryAuditLog struct {
	mu     sync.RWMutex
	events []AuditEvent
}

func NewInMemoryAuditLog() *InMemoryAuditLog {
	return &InMemoryAuditLog{}
}

func (l *InMemoryAuditLog) Record(_ context.Context, event AuditEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

// Events returns a copy of all recorded events for a given sagaID in chronological order.
func (l *InMemoryAuditLog) Events(sagaID string) []AuditEvent {
	l.mu.RLock()
	defer l.mu.RUnlock()

	var out []AuditEvent
	for _, ev := range l.events {
		if ev.SagaID == sagaID {
			out = append(out, ev)
		}
	}
	return out
}

// All returns a copy of all recorded events across all sagas.
func (l *InMemoryAuditLog) All() []AuditEvent {
	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]AuditEvent, len(l.events))
	copy(out, l.events)
	return out
}

// AuditHooks returns Hooks that emit an immutable AuditEvent to sink on every lifecycle transition.
func AuditHooks(sink AuditSink, tp TimeProvider) Hooks {
	if sink == nil {
		return Hooks{}
	}
	nowFn := func() time.Time {
		if tp != nil {
			return tp.Now()
		}
		return time.Now()
	}

	recordSaga := func(ctx context.Context, inst *Instance, evType EventType, stepIdx int, err error) {
		ev := AuditEvent{
			Timestamp:  nowFn(),
			SagaID:     inst.ID,
			SagaName:   inst.Name,
			SagaStatus: inst.Status,
			Type:       evType,
			StepIndex:  stepIdx,
		}
		if err != nil {
			ev.Error = err.Error()
		}
		sink.Record(ctx, ev)
	}

	recordStep := func(ctx context.Context, inst *Instance, ss StepState, evType EventType, attempt int, err error) {
		ev := AuditEvent{
			Timestamp:  nowFn(),
			SagaID:     inst.ID,
			SagaName:   inst.Name,
			SagaStatus: inst.Status,
			Type:       evType,
			StepName:   ss.Name,
			StepIndex:  ss.Index,
			Attempt:    attempt,
		}
		if err != nil {
			ev.Error = err.Error()
		}
		sink.Record(ctx, ev)
	}

	return Hooks{
		OnSagaStarted: func(ctx context.Context, inst *Instance) {
			recordSaga(ctx, inst, EventSagaStarted, 0, nil)
		},
		OnSagaCompleted: func(ctx context.Context, inst *Instance) {
			recordSaga(ctx, inst, EventSagaCompleted, inst.Current, nil)
		},
		OnSagaFailed: func(ctx context.Context, inst *Instance, err error) {
			recordSaga(ctx, inst, EventSagaFailed, inst.Current, err)
		},
		OnSagaCompensating: func(ctx context.Context, inst *Instance, from int) {
			recordSaga(ctx, inst, EventSagaCompensating, from, nil)
		},
		OnSagaCompensatingFinished: func(ctx context.Context, inst *Instance) {
			recordSaga(ctx, inst, EventSagaCompensatingFinished, inst.Current, nil)
		},
		OnStepStart: func(ctx context.Context, inst *Instance, ss StepState) {
			recordStep(ctx, inst, ss, EventStepStarted, ss.Attempt, nil)
		},
		OnStepSuccess: func(ctx context.Context, inst *Instance, ss StepState) {
			recordStep(ctx, inst, ss, EventStepSucceeded, ss.Attempt, nil)
		},
		OnStepFailure: func(ctx context.Context, inst *Instance, ss StepState, err error) {
			recordStep(ctx, inst, ss, EventStepFailed, ss.Attempt, err)
		},
		OnStepSkipped: func(ctx context.Context, inst *Instance, ss StepState) {
			recordStep(ctx, inst, ss, EventStepSkipped, 0, nil)
		},
		OnSagaWaiting: func(ctx context.Context, inst *Instance, ss StepState) {
			recordStep(ctx, inst, ss, EventSagaWaiting, ss.Attempt, nil)
		},
		OnStepCompensationOK: func(ctx context.Context, inst *Instance, ss StepState) {
			recordStep(ctx, inst, ss, EventStepCompensationSucceeded, ss.CompensationAttempt, nil)
		},
		OnStepCompensationKO: func(ctx context.Context, inst *Instance, ss StepState, err error) {
			recordStep(ctx, inst, ss, EventStepCompensationFailed, ss.CompensationAttempt, err)
		},
	}
}
