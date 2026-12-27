package saga

import (
	"context"
	"errors"
	"fmt"
	"time"

	cqrsifyerrors "github.com/xfrr/go-cqrsify/errors"
	"github.com/xfrr/go-cqrsify/pkg/retry"
)

// deferRetryError is returned by deferringSleeper when the computed backoff delay
// meets or exceeds CoordinatorConfig.DeferRetryThreshold, signalling Coordinator
// to persist NextRetryAt and release the lock instead of sleeping in-process.
type deferRetryError struct {
	Delay time.Duration
}

func (e deferRetryError) Error() string {
	return fmt.Sprintf("retry deferred for %s", e.Delay)
}

type deferringSleeper struct {
	base      retry.Sleeper
	threshold time.Duration
	nowFn     func() time.Time
}

func (s deferringSleeper) Sleep(ctx context.Context, d time.Duration) error {
	if s.threshold > 0 && d >= s.threshold {
		return deferRetryError{Delay: d}
	}
	return s.base.Sleep(ctx, d)
}

func (s deferringSleeper) Now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return s.base.Now()
}

// defaultSagaClassifier decides whether a saga step/compensation error should be retried.
// Panics, suspended steps, lock lease loss, context cancellation, and permanent errors are never retried.
type defaultSagaClassifier struct{}

func (defaultSagaClassifier) Retryable(err error) bool {
	if err == nil {
		return false
	}
	var panicErr stepPanicError
	if errors.As(err, &panicErr) {
		return false
	}
	if errors.Is(err, ErrStepSuspended) || errors.Is(err, ErrLockLost) || errors.Is(err, context.Canceled) {
		return false
	}
	if cqrsifyerrors.IsPermanent(err) {
		return false
	}
	if cqrsifyerrors.IsRetryable(err) || cqrsifyerrors.IsTemporary(err) {
		return true
	}
	return true
}

func stepActionRetryFactory(deferThreshold time.Duration, tp TimeProvider) RetryFactory {
	return func(step Step) *retry.Retrier {
		opts := retry.DefaultOptions()
		opts.Strategy = retry.ExponentialStrategy{
			Base:   time.Second,
			Factor: 2.0,
			Cap:    30 * time.Second,
		}
		opts.Jitter = retry.FullJitter{}
		opts.Classifier = defaultSagaClassifier{}

		applyStepRetryOverrides(&opts, step.RetryOptions)

		if deferThreshold > 0 {
			base := opts.Sleeper
			if base == nil {
				base = retry.RealSleeper{}
			}
			var nowFn func() time.Time
			if tp != nil {
				nowFn = tp.Now
			}
			opts.Sleeper = deferringSleeper{
				base:      base,
				threshold: deferThreshold,
				nowFn:     nowFn,
			}
		}

		return retry.New(opts)
	}
}

func stepCompensationRetryFactory() RetryFactory {
	return func(step Step) *retry.Retrier {
		opts := retry.DefaultOptions()
		opts.Strategy = retry.ExponentialStrategy{
			Base:   500 * time.Millisecond,
			Factor: 2.0,
			Cap:    10 * time.Second,
		}
		opts.Jitter = retry.FullJitter{}
		opts.Classifier = defaultSagaClassifier{}
		opts.MaxAttempts = 5

		applyStepRetryOverrides(&opts, step.CompensationRetryOptions)
		return retry.New(opts)
	}
}

func applyStepRetryOverrides(opts *retry.Options, override retry.Options) {
	if override.Strategy != nil {
		opts.Strategy = override.Strategy
	}
	if override.Jitter != nil {
		opts.Jitter = override.Jitter
	}
	if override.Classifier != nil {
		opts.Classifier = override.Classifier
	}
	if override.Stopper != nil {
		opts.Stopper = override.Stopper
	}
	if override.MaxAttempts != 0 {
		opts.MaxAttempts = override.MaxAttempts
	}
	if override.MaxElapsed > 0 {
		opts.MaxElapsed = override.MaxElapsed
	}
	if override.Sleeper != nil {
		opts.Sleeper = override.Sleeper
	}
	if override.Hooks.OnAttempt != nil {
		opts.Hooks.OnAttempt = override.Hooks.OnAttempt
	}
	if override.Hooks.OnRetry != nil {
		opts.Hooks.OnRetry = override.Hooks.OnRetry
	}
	if override.Hooks.OnGiveUp != nil {
		opts.Hooks.OnGiveUp = override.Hooks.OnGiveUp
	}
}
