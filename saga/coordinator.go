package saga

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/xfrr/go-cqrsify/pkg/lock"
	"github.com/xfrr/go-cqrsify/pkg/multierror"
	"github.com/xfrr/go-cqrsify/pkg/retry"
)

var (
	ErrNilDefinition = errors.New("saga definition is nil")
	ErrNilStore      = errors.New("saga store is nil")
	ErrNilLocker     = errors.New("saga locker is nil")
	ErrEmptySagaID   = errors.New("saga ID is empty")
	ErrLockLost      = errors.New("saga lock lease lost")
	ErrNotRetryable  = errors.New("saga is not eligible for compensation retry")
)

const defaultUnlockTimeout = 5 * time.Second

// stepPanicError wraps a recovered panic so default retry classifiers treat it as non-retryable.
type stepPanicError struct {
	msg string
}

func (e stepPanicError) Error() string { return e.msg }

// leaseMonitor tracks lock lease loss idempotently across goroutines.
type leaseMonitor struct {
	mu  sync.RWMutex
	err error
}

func (m *leaseMonitor) markLost(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return
	}
	if err == nil {
		m.err = ErrLockLost
		return
	}
	if !errors.Is(err, ErrLockLost) {
		m.err = fmt.Errorf("%w: %w", ErrLockLost, err)
		return
	}
	m.err = err
}

func (m *leaseMonitor) Err() error {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.err
}

func (m *leaseMonitor) IsLost() bool {
	return m.Err() != nil
}

// RetryFactory builds a retrier for a given step.
type RetryFactory func(step Step) *retry.Retrier

type CoordinatorConfig struct {
	// LockTTL is the duration for which the saga lock is held.
	// If zero or negative, the lock is held without expiration (if supported by the locker).
	LockTTL time.Duration
	// Hooks are the saga lifecycle hooks.
	Hooks Hooks
	// TimeProvider is the provider for the current time.
	TimeProvider TimeProvider
	// UUIDProvider is the provider for generating UUIDs.
	UUIDProvider UUIDProvider
	// MaxCompTime is the maximum duration for compensation.
	MaxCompTime time.Duration
	// RetryFactory builds a retrier for saga step executions.
	// If nil, a default retrier factory is used.
	RetryFactory RetryFactory
	// CompensationRetryFactory builds a retrier for saga step compensations.
	// If nil, a default retrier factory is used.
	CompensationRetryFactory RetryFactory
}

type Coordinator struct {
	def    *Definition
	store  Store
	locker lock.Locker
	cfg    CoordinatorConfig
}

type compensationTrigger string

const (
	compensationTriggerFailure                  compensationTrigger = "failure"
	compensationTriggerCancel                   compensationTrigger = "cancel"
	FailureReasonCompensationFailed                                 = "compensation_failed"
	FailureReasonCompensationDeadlineExceeded                       = "compensation_deadline_exceeded"
)

// NewCoordinator creates a new saga Coordinator.
func NewCoordinator(def *Definition, store Store, locker lock.Locker, cfg CoordinatorConfig) *Coordinator {
	if cfg.RetryFactory == nil {
		cfg.RetryFactory = stepActionRetryFactory()
	}
	if cfg.CompensationRetryFactory == nil {
		cfg.CompensationRetryFactory = stepCompensationRetryFactory()
	}
	if cfg.UUIDProvider == nil {
		cfg.UUIDProvider = DefaultUUIDProvider
	}
	if cfg.TimeProvider == nil {
		cfg.TimeProvider = DefaultTimeProvider
	}

	return &Coordinator{def: def, store: store, locker: locker, cfg: cfg}
}

// Validate checks that the coordinator's definition, store, and locker are valid.
func (c *Coordinator) Validate() error {
	if err := c.def.Validate(); err != nil {
		return err
	}
	if c.store == nil {
		return ErrNilStore
	}
	if c.locker == nil {
		return ErrNilLocker
	}
	return nil
}

// Start initiates a new saga instance with the given input and metadata.
// It returns the ID of the newly created saga instance.
func (c *Coordinator) Start(ctx context.Context, input map[string]any, metadata map[string]string) (string, error) {
	return c.StartWithState(ctx, nil, input, metadata)
}

// StartWithState initiates a new saga instance with an initial JSON-encoded shared state,
// optional input, and metadata.
func (c *Coordinator) StartWithState(ctx context.Context, state json.RawMessage, input map[string]any, metadata map[string]string) (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}

	inst, err := c.newInstance(input, metadata)
	if err != nil {
		return "", err
	}
	if len(state) > 0 {
		inst.State = append(json.RawMessage(nil), state...)
	}

	if createErr := c.store.Create(ctx, inst); createErr != nil {
		return "", createErr
	}

	if c.cfg.Hooks.OnSagaStarted != nil {
		c.cfg.Hooks.OnSagaStarted(ctx, inst)
	}
	return inst.ID, nil
}

// StartAndRun initiates a new saga instance and immediately executes it.
// If Run fails, the created saga ID is still returned alongside the error.
func (c *Coordinator) StartAndRun(ctx context.Context, input map[string]any, metadata map[string]string) (string, error) {
	id, err := c.Start(ctx, input, metadata)
	if err != nil {
		return "", err
	}
	return id, c.Run(ctx, id)
}

// Get loads the current persisted state of a saga instance.
func (c *Coordinator) Get(ctx context.Context, sagaID string) (*Instance, error) {
	if c.store == nil {
		return nil, ErrNilStore
	}
	if sagaID == "" {
		return nil, ErrEmptySagaID
	}
	return c.store.Load(ctx, sagaID)
}

// RetryCompensation retries failed or incomplete compensations for a saga instance.
// It is intended for operator / dead-letter recovery when a saga ends in StatusCompensateFailed
// or was interrupted during compensation. Already-compensated steps are not re-executed.
func (c *Coordinator) RetryCompensation(ctx context.Context, sagaID string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if sagaID == "" {
		return ErrEmptySagaID
	}

	lockCtx, cleanup, lease, err := c.acquireLockWithKeepalive(ctx, sagaID)
	if err != nil {
		return err
	}
	defer cleanup()

	inst, err := c.store.Load(lockCtx, sagaID)
	if err != nil {
		return err
	}
	if err := c.checkDefinitionVersion(inst); err != nil {
		return err
	}

	var trigger compensationTrigger
	switch inst.Status {
	case StatusCompensateFailed, StatusCompensating, StatusFailed:
		trigger = compensationTriggerFailure
	case StatusCancelled:
		trigger = compensationTriggerCancel
	default:
		return fmt.Errorf("%w: current status is %s", ErrNotRetryable, inst.Status)
	}

	// Re-arm steps that failed or were interrupted mid-compensation so compensateSteps retries only those.
	hasWork := false
	for i := c.compensationStartIndex(inst); i >= 0; i-- {
		if i >= len(inst.Steps) || i >= len(c.def.Steps) {
			continue
		}
		if c.def.Steps[i].Compensate == nil {
			continue
		}
		switch inst.Steps[i].Status {
		case StatusCompensateFailed, StatusCompensating:
			inst.Steps[i].Status = StatusCompleted
			hasWork = true
		case StatusCompleted:
			hasWork = true
		}
	}
	if !hasWork {
		return fmt.Errorf("%w: no compensable steps remaining", ErrNotRetryable)
	}

	inst.FailureReason = ""
	return c.compensate(lockCtx, inst, trigger, lease)
}

// Run executes the saga with the given ID.
// It acquires a lock to ensure exclusive execution.
func (c *Coordinator) Run(ctx context.Context, sagaID string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if sagaID == "" {
		return ErrEmptySagaID
	}

	lockCtx, cleanup, lease, err := c.acquireLockWithKeepalive(ctx, sagaID)
	if err != nil {
		return err
	}
	defer cleanup()

	inst, err := c.store.Load(lockCtx, sagaID)
	if err != nil {
		return err
	}
	if err := c.checkDefinitionVersion(inst); err != nil {
		return err
	}
	if shouldResume, trigger := c.resumeCompensationTrigger(inst); shouldResume {
		if compensationErr := c.compensate(lockCtx, inst, trigger, lease); compensationErr != nil {
			return compensationErr
		}
		if trigger == compensationTriggerCancel {
			return nil
		}
	}
	if inst.Terminal() {
		return nil
	}
	if runningStatusError := c.ensureRunningStatus(lockCtx, inst); runningStatusError != nil {
		return runningStatusError
	}

	if stepExecutionErr := c.runSteps(lockCtx, inst, lease); stepExecutionErr != nil {
		// If the lock lease was lost, abort immediately without mutating saga status
		// or running compensation to prevent split-brain with another worker.
		if kaErr := lease.Err(); kaErr != nil {
			return kaErr
		}
		if errors.Is(stepExecutionErr, ErrLockLost) {
			return stepExecutionErr
		}
		// If the caller's context was cancelled (e.g., worker shutdown), stop cleanly
		// without triggering business compensation so another worker can resume.
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if c.cfg.Hooks.OnSagaFailed != nil {
			c.cfg.Hooks.OnSagaFailed(lockCtx, inst, stepExecutionErr)
		}
		// mark failed and compensate
		if setErr := c.setSagaStatus(lockCtx, inst, StatusFailed); setErr != nil {
			return setErr
		}
		if compensationErr := c.compensate(lockCtx, inst, compensationTriggerFailure, lease); compensationErr != nil {
			if errors.Is(compensationErr, ErrLockLost) {
				return compensationErr
			}
			return fmt.Errorf("step execution failed: %w; compensation failed: %w", stepExecutionErr, compensationErr)
		}
		return stepExecutionErr
	}

	if kaErr := lease.Err(); kaErr != nil {
		return kaErr
	}

	if setStatusError := c.setSagaStatus(lockCtx, inst, StatusCompleted); setStatusError != nil {
		return setStatusError
	}
	if c.cfg.Hooks.OnSagaCompleted != nil {
		c.cfg.Hooks.OnSagaCompleted(lockCtx, inst)
	}
	return nil
}

// Cancel aborts the saga with the given ID and triggers compensation.
// It returns an immediate error if the saga is already in a terminal state.
func (c *Coordinator) Cancel(ctx context.Context, sagaID string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if sagaID == "" {
		return ErrEmptySagaID
	}

	lockCtx, cleanup, lease, err := c.acquireLockWithKeepalive(ctx, sagaID)
	if err != nil {
		return err
	}
	defer cleanup()

	inst, err := c.store.Load(lockCtx, sagaID)
	if err != nil {
		return err
	}
	if err := c.checkDefinitionVersion(inst); err != nil {
		return err
	}
	if inst.Terminal() {
		return ErrAlreadyTerminal
	}
	if sagaStatusErr := c.setSagaStatus(lockCtx, inst, StatusCancelled); sagaStatusErr != nil {
		return sagaStatusErr
	}
	return c.compensate(lockCtx, inst, compensationTriggerCancel, lease)
}

func (c *Coordinator) newInstance(input map[string]any, metadata map[string]string) (*Instance, error) {
	now := c.now()
	id, err := c.cfg.UUIDProvider.New()
	if err != nil {
		return nil, fmt.Errorf("failed to generate saga ID: %w", err)
	}

	inst := &Instance{
		ID:                id,
		Name:              c.def.Name,
		DefinitionVersion: c.def.Version,
		Input:             input,
		Status:            StatusPending,
		CreatedAt:         now,
		UpdatedAt:         now,
		Current:           0,
		Revision:          0,
		Steps:             make([]StepState, len(c.def.Steps)),
		Metadata:          metadata,
	}
	for i, st := range c.def.Steps {
		inst.Steps[i] = StepState{
			Index:  i,
			Name:   st.Name,
			Status: StatusPending,
			Data:   map[string]any{},
		}
	}
	return inst, nil
}

func (c *Coordinator) checkDefinitionVersion(inst *Instance) error {
	if c.def.Version > 0 && inst.DefinitionVersion > 0 && inst.DefinitionVersion != c.def.Version {
		return fmt.Errorf(
			"%w: instance %q has version %d, coordinator has version %d",
			ErrDefinitionVersionMismatch,
			inst.ID,
			inst.DefinitionVersion,
			c.def.Version,
		)
	}
	return nil
}

func (c *Coordinator) ensureRunningStatus(ctx context.Context, inst *Instance) error {
	if inst.Status != StatusPending {
		return nil
	}
	return c.setSagaStatus(ctx, inst, StatusRunning)
}

// lock acquisition with keepalive support and optional fencing lease.
func (c *Coordinator) acquireLockWithKeepalive(
	ctx context.Context,
	sagaID string,
) (context.Context, func(), *leaseMonitor, error) {
	lockKey := fmt.Sprintf("saga:%s", sagaID)

	var (
		renewFn  func(context.Context, time.Duration) (bool, error)
		unlockFn func(context.Context) error
	)

	if leaseLocker, ok := c.locker.(lock.LeaseLocker); ok {
		lease, acquired, err := leaseLocker.AcquireLease(ctx, lockKey, c.cfg.LockTTL)
		if err != nil {
			return nil, func() {}, nil, err
		}
		if !acquired {
			return nil, func() {}, nil, ErrLocked
		}
		renewFn = lease.Renew
		unlockFn = lease.Unlock
	} else {
		isLocked, err := c.locker.TryLock(ctx, lockKey, c.cfg.LockTTL)
		if err != nil {
			return nil, func() {}, nil, err
		}
		if !isLocked {
			return nil, func() {}, nil, ErrLocked
		}
		if renewer, isRenewer := c.locker.(lock.Renewer); isRenewer {
			renewFn = func(rctx context.Context, ttl time.Duration) (bool, error) {
				return renewer.Renew(rctx, lockKey, ttl)
			}
		}
		unlockFn = func(uctx context.Context) error {
			return c.locker.Unlock(uctx, lockKey)
		}
	}

	var wg sync.WaitGroup
	monitor := &leaseMonitor{}
	lockCtx, cancel := context.WithCancel(ctx)
	stopKeepalive := make(chan struct{})
	if renewFn != nil && c.cfg.LockTTL > 0 {
		wg.Go(func() {
			c.keepalive(lockCtx, cancel, renewFn, stopKeepalive, monitor)
		})
	}

	cleanup := func() {
		close(stopKeepalive)
		cancel()
		wg.Wait()
		// Avoid unlocking a key we no longer own when using non-fenced lockers.
		if monitor.IsLost() {
			return
		}
		unlockCtx, unlockCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultUnlockTimeout)
		defer unlockCancel()
		_ = unlockFn(unlockCtx)
	}
	return lockCtx, cleanup, monitor, nil
}

// keepalive periodically refreshes the lock lease. If it fails or the lease is lost,
// it records the loss, cancels lockCtx immediately, and exits.
func (c *Coordinator) keepalive(
	ctx context.Context,
	cancel context.CancelFunc,
	renewFn func(context.Context, time.Duration) (bool, error),
	stop <-chan struct{},
	monitor *leaseMonitor,
) {
	const minInterval = time.Second
	const keepAliveIntervalDivisor = 3

	interval := c.cfg.LockTTL / keepAliveIntervalDivisor
	if interval <= 0 {
		interval = minInterval
	}
	t := time.NewTicker(interval)
	defer t.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-t.C:
			ok, err := renewFn(ctx, c.cfg.LockTTL)
			if err != nil || !ok {
				monitor.markLost(ifErr(err, ErrLockLost))
				cancel()
				return
			}
		}
	}
}

func (c *Coordinator) runSteps(ctx context.Context, inst *Instance, lease *leaseMonitor) error {
	for inst.Current < len(c.def.Steps) {
		if err := lease.Err(); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}

		step := c.def.Steps[inst.Current]
		ss := &inst.Steps[inst.Current]

		// skip if already persisted as completed.
		if ss.Status == StatusCompleted {
			inst.Current++
			continue
		}

		if err := c.runSingleStep(ctx, inst, &step, ss, lease); err != nil {
			return err
		}
	}
	return nil
}

func (c *Coordinator) runSingleStep(
	ctx context.Context,
	inst *Instance,
	step *Step,
	ss *StepState,
	lease *leaseMonitor,
) error {
	r := c.cfg.RetryFactory(*step)

	return r.Do(ctx, func(runCtx context.Context) error {
		if err := lease.Err(); err != nil {
			return err
		}

		execCtx, cancel := c.withStepTimeout(runCtx, step.Timeout)
		if cancel != nil {
			defer cancel()
		}

		ex := c.buildExecution(inst, ss)
		if err := c.markStepAttemptStart(execCtx, inst, *step, ss, ex.IdempotencyKey()); err != nil {
			return err
		}

		if err := c.executeAction(execCtx, inst, ss, step, ex, lease); err != nil {
			return err
		}

		if err := lease.Err(); err != nil {
			return err
		}
		return c.markStepSuccess(execCtx, inst, ss, ex.StepData)
	})
}

func (c *Coordinator) withStepTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, nil
	}
	return context.WithTimeout(ctx, timeout)
}

func (c *Coordinator) buildExecution(inst *Instance, ss *StepState) *Execution {
	return &Execution{
		SagaID:    inst.ID,
		Def:       c.def,
		Instance:  inst,
		StepIndex: inst.Current,
		StepData:  ss.Data,
	}
}

func (c *Coordinator) resumeCompensationTrigger(inst *Instance) (bool, compensationTrigger) {
	if inst == nil {
		return false, ""
	}

	if !c.hasIncompleteCompensation(inst) {
		return false, ""
	}

	switch inst.Status {
	case StatusCompensating, StatusFailed:
		return true, compensationTriggerFailure
	case StatusCancelled:
		return true, compensationTriggerCancel
	default:
		return false, ""
	}
}

func (c *Coordinator) hasIncompleteCompensation(inst *Instance) bool {
	for i := c.compensationStartIndex(inst); i >= 0; i-- {
		if i >= len(inst.Steps) || c.def == nil || i >= len(c.def.Steps) {
			continue
		}
		ss := inst.Steps[i]
		if ss.Status == StatusCompleted && c.def.Steps[i].Compensate != nil {
			return true
		}
	}
	return false
}

func (c *Coordinator) compensationStartIndex(inst *Instance) int {
	if inst == nil {
		return -1
	}
	if len(inst.Steps) == 0 {
		return -1
	}
	if inst.Current <= 0 {
		return 0
	}
	startIdx := inst.Current - 1
	if startIdx >= len(inst.Steps) {
		return len(inst.Steps) - 1
	}
	return startIdx
}

func (c *Coordinator) compensate(
	ctx context.Context,
	inst *Instance,
	trigger compensationTrigger,
	lease *leaseMonitor,
) error {
	startIdx := c.compensationStartIndex(inst)
	if startIdx < 0 {
		c.finishCompensationStatus(inst, trigger, false, false)
		return c.store.Save(ctx, inst)
	}

	if c.cfg.Hooks.OnSagaCompensating != nil {
		c.cfg.Hooks.OnSagaCompensating(ctx, inst, startIdx)
	}

	if err := c.beginCompensation(ctx, inst); err != nil {
		return err
	}

	merr, deadlineExceeded, lockErr := c.compensateSteps(ctx, inst, startIdx, lease)
	if lockErr != nil {
		return lockErr
	}
	if deadlineExceeded {
		merr.Append(ErrCompensationDeadlineExceeded)
	}
	c.finishCompensationStatus(inst, trigger, merr.HasErrors(), deadlineExceeded)

	if err := c.store.Save(ctx, inst); err != nil {
		return err
	}
	if c.cfg.Hooks.OnSagaCompensatingFinished != nil {
		c.cfg.Hooks.OnSagaCompensatingFinished(ctx, inst)
	}
	return merr.ErrorOrNil()
}

func (c *Coordinator) beginCompensation(ctx context.Context, inst *Instance) error {
	inst.Status = StatusCompensating
	inst.UpdatedAt = c.now()
	return c.store.Save(ctx, inst)
}

func (c *Coordinator) compensateSteps(
	ctx context.Context,
	inst *Instance,
	startIdx int,
	lease *leaseMonitor,
) (*multierror.MultiError, bool, error) {
	merr := multierror.New()

	var deadline time.Time
	compCtx := ctx
	var cancelComp context.CancelFunc
	if c.cfg.MaxCompTime > 0 {
		deadline = c.now().Add(c.cfg.MaxCompTime)
		compCtx, cancelComp = context.WithTimeout(ctx, c.cfg.MaxCompTime)
		defer cancelComp()
	}

	deadlineExceeded := false

	for i := startIdx; i >= 0; i-- {
		if err := lease.Err(); err != nil {
			return merr, false, err
		}

		step := c.def.Steps[i]
		ss := &inst.Steps[i]
		if ss.Status != StatusCompleted || step.Compensate == nil {
			continue
		}

		if !deadline.IsZero() && c.now().After(deadline) {
			deadlineExceeded = true
			break
		}

		if err := c.compensateStep(compCtx, inst, i, &step, ss, lease); err != nil {
			if kaErr := lease.Err(); kaErr != nil {
				return merr, false, kaErr
			}
			if errors.Is(err, ErrLockLost) {
				return merr, false, err
			}
			if !deadline.IsZero() && (c.now().After(deadline) || errors.Is(compCtx.Err(), context.DeadlineExceeded)) {
				deadlineExceeded = true
				break
			}
			merr.Append(err)
			continue
		}
	}

	return merr, deadlineExceeded, nil
}

func (c *Coordinator) compensateStep(
	ctx context.Context,
	inst *Instance,
	index int,
	step *Step,
	ss *StepState,
	lease *leaseMonitor,
) error {
	ss.Status = StatusCompensating
	ss.StartedAt = c.now()
	inst.UpdatedAt = ss.StartedAt
	if err := c.store.Save(ctx, inst); err != nil {
		return err
	}

	ex := &Execution{
		SagaID:    inst.ID,
		Def:       c.def,
		Instance:  inst,
		StepIndex: index,
		StepData:  ss.Data,
	}

	timeout := step.CompensationTimeout
	if timeout <= 0 {
		timeout = step.Timeout
	}

	cr := c.cfg.CompensationRetryFactory(*step)
	compensationErr := cr.Do(ctx, func(runCtx context.Context) error {
		if err := lease.Err(); err != nil {
			return err
		}

		execCtx, cancel := c.withStepTimeout(runCtx, timeout)
		if cancel != nil {
			defer cancel()
		}

		ss.CompensationAttempt++
		inst.UpdatedAt = c.now()
		if err := c.store.Save(execCtx, inst); err != nil {
			return err
		}

		return c.executeCompensation(execCtx, inst, ss, step, ex, lease)
	})

	if kaErr := lease.Err(); kaErr != nil {
		return kaErr
	}
	if errors.Is(compensationErr, ErrLockLost) {
		return compensationErr
	}

	if compensationErr != nil {
		ss.Status = StatusCompensateFailed
		ss.ErrorMsg = "compensation: " + compensationErr.Error()
		inst.FailureReason = FailureReasonCompensationFailed
		ss.FinishedAt = c.now()
		inst.UpdatedAt = ss.FinishedAt
		if err := c.store.Save(ctx, inst); err != nil {
			return err
		}
		return compensationErr
	}

	ss.Status = StatusCompensateSuccess
	ss.ErrorMsg = ""
	ss.FinishedAt = c.now()
	inst.UpdatedAt = ss.FinishedAt
	if c.cfg.Hooks.OnStepCompensationOK != nil {
		c.cfg.Hooks.OnStepCompensationOK(ctx, inst, *ss)
	}
	return c.store.Save(ctx, inst)
}

func (c *Coordinator) finishCompensationStatus(
	inst *Instance,
	trigger compensationTrigger,
	hasErrors bool,
	deadlineExceeded bool,
) {
	inst.UpdatedAt = c.now()
	switch {
	case deadlineExceeded:
		inst.Status = StatusCompensateFailed
		inst.FailureReason = FailureReasonCompensationDeadlineExceeded
	case hasErrors:
		inst.Status = StatusCompensateFailed
		if inst.FailureReason == "" {
			inst.FailureReason = FailureReasonCompensationFailed
		}
	default:
		if trigger == compensationTriggerCancel {
			inst.Status = StatusCancelled
			return
		}
		inst.Status = StatusCompensateSuccess
	}
}

func (c *Coordinator) executeAction(
	ctx context.Context,
	inst *Instance,
	ss *StepState,
	step *Step,
	ex *Execution,
	lease *leaseMonitor,
) (err error) {
	defer func() {
		if r := recover(); r != nil {
			panicErr := stepPanicError{msg: fmt.Sprintf("step %q panicked: %v", step.Name, r)}
			c.onStepFailure(ctx, inst, ss, panicErr)
			ss.Status = StatusFailed
			ss.FinishedAt = c.now()
			inst.FailureReason = "step_action_panicked"
			if saveErr := c.store.Save(ctx, inst); saveErr != nil {
				err = fmt.Errorf("step panic and save failure state: %w: %v", panicErr, saveErr)
				return
			}
			err = panicErr
		}
	}()

	if actionErr := step.Action(ex.WithStepContext(ctx), ex); actionErr != nil {
		// If lock was lost while the step was running, do not mutate persisted state.
		if kaErr := lease.Err(); kaErr != nil {
			return kaErr
		}
		c.onStepFailure(ctx, inst, ss, actionErr)
		ss.Status = StatusFailed
		ss.FinishedAt = c.now()
		inst.FailureReason = "step_action_failed"
		if saveErr := c.store.Save(ctx, inst); saveErr != nil {
			return fmt.Errorf("step action failed: %w; save failure state failed: %v", actionErr, saveErr)
		}
		return actionErr
	}

	return nil
}

func (c *Coordinator) executeCompensation(
	ctx context.Context,
	inst *Instance,
	ss *StepState,
	step *Step,
	ex *Execution,
	lease *leaseMonitor,
) (err error) {
	defer func() {
		if r := recover(); r != nil {
			panicErr := stepPanicError{msg: fmt.Sprintf("compensation of step %q panicked: %v", step.Name, r)}
			c.onCompensationFailure(ctx, inst, ss, panicErr)
			if saveErr := c.store.Save(ctx, inst); saveErr != nil {
				err = fmt.Errorf("compensation panic and save failure state: %w: %v", panicErr, saveErr)
				return
			}
			err = panicErr
		}
	}()

	if compensationErr := step.Compensate(ex.WithCompensationContext(ctx), ex); compensationErr != nil {
		if kaErr := lease.Err(); kaErr != nil {
			return kaErr
		}
		c.onCompensationFailure(ctx, inst, ss, compensationErr)
		inst.FailureReason = FailureReasonCompensationFailed
		if saveErr := c.store.Save(ctx, inst); saveErr != nil {
			return fmt.Errorf("compensation failed: %w; save failure state failed: %v", compensationErr, saveErr)
		}
		return compensationErr
	}

	return nil
}

func (c *Coordinator) setSagaStatus(ctx context.Context, inst *Instance, s Status) error {
	inst.Status = s
	inst.UpdatedAt = c.now()
	return c.store.Save(ctx, inst)
}

func (c *Coordinator) markStepAttemptStart(ctx context.Context, inst *Instance, step Step, ss *StepState, idempotencyKey string) error {
	ss.Status = StatusRunning
	ss.Attempt++
	if step.IdempotencyFn != nil {
		ss.LastIdempotencyKey = idempotencyKey
	}
	ss.StartedAt = c.now()
	inst.UpdatedAt = ss.StartedAt

	if c.cfg.Hooks.OnStepStart != nil {
		c.cfg.Hooks.OnStepStart(ctx, inst, *ss)
	}
	return c.store.Save(ctx, inst)
}

func (c *Coordinator) markStepSuccess(ctx context.Context, inst *Instance, ss *StepState, newData map[string]any) error {
	ss.Status = StatusCompleted
	ss.FinishedAt = c.now()
	ss.ErrorMsg = ""
	if newData != nil {
		ss.Data = newData
	}
	inst.Current++
	inst.UpdatedAt = ss.FinishedAt

	if c.cfg.Hooks.OnStepSuccess != nil {
		c.cfg.Hooks.OnStepSuccess(ctx, inst, *ss)
	}
	return c.store.Save(ctx, inst)
}

func (c *Coordinator) onStepFailure(ctx context.Context, inst *Instance, ss *StepState, err error) {
	ss.ErrorMsg = err.Error()
	if c.cfg.Hooks.OnStepFailure != nil {
		c.cfg.Hooks.OnStepFailure(ctx, inst, *ss, err)
	}
}

func (c *Coordinator) onCompensationFailure(ctx context.Context, inst *Instance, ss *StepState, err error) {
	ss.ErrorMsg = "compensation: " + err.Error()
	if c.cfg.Hooks.OnStepCompensationKO != nil {
		c.cfg.Hooks.OnStepCompensationKO(ctx, inst, *ss, err)
	}
}

func (c *Coordinator) now() time.Time {
	if c.cfg.TimeProvider != nil {
		return c.cfg.TimeProvider.Now()
	}
	return time.Now()
}

func ifErr(err error, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}
