package saga

import "context"

type Hooks struct {
	// OnSagaStarted is called when a saga is started.
	OnSagaStarted func(context.Context, *Instance)
	// OnSagaCompleted is called when a saga completes successfully.
	OnSagaCompleted func(context.Context, *Instance)
	// OnSagaFailed is called when a saga fails and compensation has been triggered.
	OnSagaFailed func(context.Context, *Instance, error)
	// OnSagaCompensating is called when a saga starts compensating.
	OnSagaCompensating func(context.Context, *Instance, int) // from step index
	// OnSagaCompensatingFinished is called when a saga has finished compensating.
	OnSagaCompensatingFinished func(context.Context, *Instance)
	// OnStepStart is called when a step is started.
	OnStepStart func(context.Context, *Instance, StepState)
	// OnStepSuccess is called when a step is completed successfully.
	OnStepSuccess func(context.Context, *Instance, StepState)
	// OnStepFailure is called when a step fails.
	OnStepFailure func(context.Context, *Instance, StepState, error)
	// OnStepCompensationOK is called when a step compensation is successful.
	OnStepCompensationOK func(context.Context, *Instance, StepState)
	// OnStepCompensationKO is called when a step compensation fails.
	OnStepCompensationKO func(context.Context, *Instance, StepState, error)
	// OnStepSkipped is called when a conditional step is skipped because its When predicate returned false.
	OnStepSkipped func(context.Context, *Instance, StepState)
	// OnSagaWaiting is called when a saga enters StatusWaiting (awaiting an external signal or deferred retry).
	OnSagaWaiting func(context.Context, *Instance, StepState)
}

// CombineHooks merges multiple Hooks structs into one, invoking each non-nil callback in order.
func CombineHooks(list ...Hooks) Hooks {
	return Hooks{
		OnSagaStarted: func(ctx context.Context, inst *Instance) {
			for _, h := range list {
				if h.OnSagaStarted != nil {
					h.OnSagaStarted(ctx, inst)
				}
			}
		},
		OnSagaCompleted: func(ctx context.Context, inst *Instance) {
			for _, h := range list {
				if h.OnSagaCompleted != nil {
					h.OnSagaCompleted(ctx, inst)
				}
			}
		},
		OnSagaFailed: func(ctx context.Context, inst *Instance, err error) {
			for _, h := range list {
				if h.OnSagaFailed != nil {
					h.OnSagaFailed(ctx, inst, err)
				}
			}
		},
		OnSagaCompensating: func(ctx context.Context, inst *Instance, from int) {
			for _, h := range list {
				if h.OnSagaCompensating != nil {
					h.OnSagaCompensating(ctx, inst, from)
				}
			}
		},
		OnSagaCompensatingFinished: func(ctx context.Context, inst *Instance) {
			for _, h := range list {
				if h.OnSagaCompensatingFinished != nil {
					h.OnSagaCompensatingFinished(ctx, inst)
				}
			}
		},
		OnStepStart: func(ctx context.Context, inst *Instance, ss StepState) {
			for _, h := range list {
				if h.OnStepStart != nil {
					h.OnStepStart(ctx, inst, ss)
				}
			}
		},
		OnStepSuccess: func(ctx context.Context, inst *Instance, ss StepState) {
			for _, h := range list {
				if h.OnStepSuccess != nil {
					h.OnStepSuccess(ctx, inst, ss)
				}
			}
		},
		OnStepFailure: func(ctx context.Context, inst *Instance, ss StepState, err error) {
			for _, h := range list {
				if h.OnStepFailure != nil {
					h.OnStepFailure(ctx, inst, ss, err)
				}
			}
		},
		OnStepCompensationOK: func(ctx context.Context, inst *Instance, ss StepState) {
			for _, h := range list {
				if h.OnStepCompensationOK != nil {
					h.OnStepCompensationOK(ctx, inst, ss)
				}
			}
		},
		OnStepCompensationKO: func(ctx context.Context, inst *Instance, ss StepState, err error) {
			for _, h := range list {
				if h.OnStepCompensationKO != nil {
					h.OnStepCompensationKO(ctx, inst, ss, err)
				}
			}
		},
		OnStepSkipped: func(ctx context.Context, inst *Instance, ss StepState) {
			for _, h := range list {
				if h.OnStepSkipped != nil {
					h.OnStepSkipped(ctx, inst, ss)
				}
			}
		},
		OnSagaWaiting: func(ctx context.Context, inst *Instance, ss StepState) {
			for _, h := range list {
				if h.OnSagaWaiting != nil {
					h.OnSagaWaiting(ctx, inst, ss)
				}
			}
		},
	}
}
