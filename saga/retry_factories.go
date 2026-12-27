package saga

import (
	"context"
	"errors"
	"time"

	cqrsifyerrors "github.com/xfrr/go-cqrsify/errors"
	"github.com/xfrr/go-cqrsify/pkg/retry"
)

// defaultSagaClassifier decides whether a saga step/compensation error should be retried.
// Panics, lock lease loss, context cancellation, and permanent errors are never retried.
type defaultSagaClassifier struct{}

func (defaultSagaClassifier) Retryable(err error) bool {
	if err == nil {
		return false
	}
	var panicErr stepPanicError
	if errors.As(err, &panicErr) {
		return false
	}
	if errors.Is(err, ErrLockLost) || errors.Is(err, context.Canceled) {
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

func stepActionRetryFactory() RetryFactory {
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
