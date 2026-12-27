package saga

import (
	"context"
	"errors"
	"sync"
	"time"
)

var (
	ErrNilCoordinator         = errors.New("saga coordinator is nil")
	ErrRunnerAlreadyRunning   = errors.New("saga runner is already running")
	ErrRunnerNotRunning       = errors.New("saga runner is not running")
	ErrQueryStoreNotSupported = errors.New("saga store does not implement QueryStore")
)

const (
	defaultRunnerConcurrency    = 4
	defaultRunnerQueueSize      = 128
	defaultRunnerSweepInterval  = 5 * time.Second
	defaultRunnerStaleAfter     = 30 * time.Second
	defaultRunnerSweepBatchSize = 50
)

// RunnerConfig configures the asynchronous saga Runner and Recovery Sweeper.
type RunnerConfig struct {
	// Concurrency is the number of worker goroutines executing sagas in parallel.
	// Defaults to 4 if <= 0.
	Concurrency int
	// QueueSize is the buffered channel capacity for queued saga IDs.
	// Defaults to 128 if <= 0.
	QueueSize int
	// SweepInterval controls how often the recovery sweeper scans for pending/stale sagas.
	// If 0, defaults to 5s. If < 0, periodic sweeping is disabled (SweepOnce can still be called manually).
	SweepInterval time.Duration
	// StaleAfter is the inactivity threshold after which RUNNING/COMPENSATING/FAILED/CANCELLED
	// sagas are considered stale and eligible for recovery.
	// Defaults to 2*LockTTL if LockTTL > 0, otherwise 30s.
	StaleAfter time.Duration
	// SweepBatchSize is the maximum number of sagas fetched per sweep cycle.
	// Defaults to 50 if <= 0.
	SweepBatchSize int
	// OnError is invoked when a worker or sweeper encounters an error.
	// ErrLocked errors are ignored by default unless ReportLockContention is true.
	OnError func(ctx context.Context, sagaID string, err error)
	// ReportLockContention controls whether ErrLocked errors are passed to OnError.
	ReportLockContention bool
}

// Runner manages a pool of workers that execute sagas asynchronously and an optional
// periodic recovery sweeper that resumes pending or orphaned sagas.
type Runner struct {
	coord *Coordinator
	cfg   RunnerConfig

	mu            sync.Mutex
	running       bool
	stopping      bool
	queue         chan string
	stopAccepting chan struct{}
	inFlight      map[string]struct{}
	runCtx        context.Context
	cancelRun     context.CancelFunc
	sweeperStop   chan struct{}
	sweeperWg     sync.WaitGroup
	enqueueWg     sync.WaitGroup
	workersWg     sync.WaitGroup
}

// NewRunner creates a new Runner bound to the given Coordinator.
func NewRunner(coord *Coordinator, cfg RunnerConfig) (*Runner, error) {
	if coord == nil {
		return nil, ErrNilCoordinator
	}
	if err := coord.Validate(); err != nil {
		return nil, err
	}

	if cfg.Concurrency <= 0 {
		cfg.Concurrency = defaultRunnerConcurrency
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultRunnerQueueSize
	}
	if cfg.SweepInterval == 0 {
		cfg.SweepInterval = defaultRunnerSweepInterval
	}
	if cfg.StaleAfter <= 0 {
		if coord.cfg.LockTTL > 0 {
			cfg.StaleAfter = coord.cfg.LockTTL * 2
		} else {
			cfg.StaleAfter = defaultRunnerStaleAfter
		}
	}
	if cfg.SweepBatchSize <= 0 {
		cfg.SweepBatchSize = defaultRunnerSweepBatchSize
	}

	return &Runner{
		coord:    coord,
		cfg:      cfg,
		inFlight: map[string]struct{}{},
	}, nil
}

// Start launches the worker pool and, if supported by the store and enabled,
// the periodic recovery sweeper.
func (r *Runner) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.running {
		return ErrRunnerAlreadyRunning
	}

	r.running = true
	r.stopping = false
	r.queue = make(chan string, r.cfg.QueueSize)
	r.stopAccepting = make(chan struct{})
	r.inFlight = map[string]struct{}{}
	r.runCtx, r.cancelRun = context.WithCancel(ctx)
	r.sweeperStop = make(chan struct{})

	for range r.cfg.Concurrency {
		r.workersWg.Add(1)
		go r.workerLoop(r.runCtx, r.queue)
	}

	if r.cfg.SweepInterval > 0 {
		if _, ok := r.coord.store.(QueryStore); ok {
			r.sweeperWg.Add(1)
			go r.sweepLoop(r.runCtx, r.sweeperStop)
		}
	}

	return nil
}

// Stop gracefully shuts down the runner. It stops the sweeper, prevents new enqueues,
// drains queued sagas, and waits for active workers until they finish or ctx expires.
func (r *Runner) Stop(ctx context.Context) error {
	r.mu.Lock()
	if !r.running || r.stopping {
		r.mu.Unlock()
		return nil
	}
	r.stopping = true
	sweeperStop := r.sweeperStop
	stopAccepting := r.stopAccepting
	queue := r.queue
	cancelRun := r.cancelRun
	r.mu.Unlock()

	close(sweeperStop)
	r.sweeperWg.Wait()

	close(stopAccepting)
	r.enqueueWg.Wait()

	close(queue)

	done := make(chan struct{})
	go func() {
		r.workersWg.Wait()
		close(done)
	}()

	var stopErr error
	select {
	case <-done:
	case <-ctx.Done():
		cancelRun()
		<-done
		stopErr = ctx.Err()
	}

	cancelRun()

	r.mu.Lock()
	r.running = false
	r.stopping = false
	r.mu.Unlock()

	return stopErr
}

// Enqueue schedules a saga ID for asynchronous execution by the worker pool.
// If the same saga ID is already queued or running in this runner, Enqueue is a no-op.
func (r *Runner) Enqueue(ctx context.Context, sagaID string) error {
	if sagaID == "" {
		return ErrEmptySagaID
	}

	r.mu.Lock()
	if !r.running || r.stopping {
		r.mu.Unlock()
		return ErrRunnerNotRunning
	}
	if _, exists := r.inFlight[sagaID]; exists {
		r.mu.Unlock()
		return nil
	}
	r.inFlight[sagaID] = struct{}{}
	r.enqueueWg.Add(1)
	queue := r.queue
	stopAccepting := r.stopAccepting
	runCtx := r.runCtx
	r.mu.Unlock()
	defer r.enqueueWg.Done()

	select {
	case queue <- sagaID:
		return nil
	case <-stopAccepting:
		r.clearInFlight(sagaID)
		return ErrRunnerNotRunning
	case <-ctx.Done():
		r.clearInFlight(sagaID)
		return ctx.Err()
	case <-runCtx.Done():
		r.clearInFlight(sagaID)
		return ErrRunnerNotRunning
	}
}

// StartAsync creates a new saga instance and immediately enqueues it for background execution.
func (r *Runner) StartAsync(ctx context.Context, input map[string]any, metadata map[string]string) (string, error) {
	id, err := r.coord.Start(ctx, input, metadata)
	if err != nil {
		return "", err
	}
	if err := r.Enqueue(ctx, id); err != nil {
		return id, err
	}
	return id, nil
}

// SweepOnce scans the QueryStore for pending or stale saga instances and enqueues them.
// Returns the number of newly enqueued sagas.
func (r *Runner) SweepOnce(ctx context.Context) (int, error) {
	qs, ok := r.coord.store.(QueryStore)
	if !ok {
		return 0, ErrQueryStoreNotSupported
	}

	staleBefore := r.coord.now().Add(-r.cfg.StaleAfter)
	instances, err := qs.FindRecoverable(ctx, r.coord.def.Name, staleBefore, r.cfg.SweepBatchSize)
	if err != nil {
		return 0, err
	}

	enqueued := 0
	for _, inst := range instances {
		if !r.isEligibleForRun(inst) {
			continue
		}
		if err := r.Enqueue(ctx, inst.ID); err != nil {
			if errors.Is(err, ErrRunnerNotRunning) {
				return enqueued, nil
			}
			return enqueued, err
		}
		enqueued++
	}
	return enqueued, nil
}

func (r *Runner) isEligibleForRun(inst *Instance) bool {
	if inst == nil {
		return false
	}
	if inst.Status == StatusWaiting {
		now := r.coord.now()
		dueRetry := !inst.NextRetryAt.IsZero() && !now.Before(inst.NextRetryAt)
		expiredWait := !inst.WaitDeadline.IsZero() && now.After(inst.WaitDeadline)
		return dueRetry || expiredWait
	}
	if !inst.Terminal() {
		return true
	}
	shouldResume, _ := r.coord.resumeCompensationTrigger(inst)
	return shouldResume
}

func (r *Runner) sweepLoop(ctx context.Context, stop <-chan struct{}) {
	defer r.sweeperWg.Done()

	ticker := time.NewTicker(r.cfg.SweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := r.SweepOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
				r.reportError(ctx, "", err)
			}
		}
	}
}

func (r *Runner) workerLoop(ctx context.Context, queue <-chan string) {
	defer r.workersWg.Done()

	for sagaID := range queue {
		err := r.coord.Run(ctx, sagaID)
		r.clearInFlight(sagaID)
		if err != nil {
			if errors.Is(err, ErrLocked) && !r.cfg.ReportLockContention {
				continue
			}
			r.reportError(ctx, sagaID, err)
		}
	}
}

func (r *Runner) clearInFlight(sagaID string) {
	r.mu.Lock()
	delete(r.inFlight, sagaID)
	r.mu.Unlock()
}

func (r *Runner) reportError(ctx context.Context, sagaID string, err error) {
	if r.cfg.OnError != nil {
		r.cfg.OnError(ctx, sagaID, err)
	}
}
