package lock

import (
	"context"
	"time"
)

// Locker represents a lock mechanism.
type Locker interface {
	// TryLock tries to acquire a lock for key with TTL, returns true if acquired.
	TryLock(ctx context.Context, key string, ttl time.Duration) (bool, error)
	// Unlock releases the lock for key previously acquired.
	Unlock(ctx context.Context, key string) error
}

// Renewer represents a lock renewer mechanism.
type Renewer interface {
	// Renew renews the lock for key with new TTL.
	Renew(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

// Lease represents an owned lock lease identified by a unique fencing token.
// Operations on a Lease only affect the lock if the token still matches the current owner.
type Lease interface {
	Key() string
	Token() string
	Renew(ctx context.Context, ttl time.Duration) (bool, error)
	Unlock(ctx context.Context) error
}

// LeaseLocker is an optional interface implemented by lockers that support
// owner-scoped leases to prevent cross-worker unlocks and renewals.
type LeaseLocker interface {
	AcquireLease(ctx context.Context, key string, ttl time.Duration) (Lease, bool, error)
}
