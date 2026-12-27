package lock

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

var (
	_ Locker      = (*InMemoryLocker)(nil)
	_ Renewer     = (*InMemoryLocker)(nil)
	_ LeaseLocker = (*InMemoryLocker)(nil)
)

type inMemoryEntry struct {
	token     string
	expiresAt time.Time // zero value means no expiration
}

func (e inMemoryEntry) isExpired(now time.Time) bool {
	return !e.expiresAt.IsZero() && !e.expiresAt.After(now)
}

// InMemoryLocker is a simple in-memory lock implementation.
type InMemoryLocker struct {
	mu      sync.Mutex
	keys    map[string]inMemoryEntry
	nextSeq atomic.Uint64
}

// NewInMemoryLocker creates a new InMemoryLocker.
func NewInMemoryLocker() *InMemoryLocker {
	return &InMemoryLocker{keys: map[string]inMemoryEntry{}}
}

func (l *InMemoryLocker) TryLock(_ context.Context, key string, ttl time.Duration) (bool, error) {
	_, acquired, err := l.acquire(key, ttl)
	return acquired, err
}

func (l *InMemoryLocker) AcquireLease(_ context.Context, key string, ttl time.Duration) (Lease, bool, error) {
	token, acquired, err := l.acquire(key, ttl)
	if err != nil || !acquired {
		return nil, false, err
	}
	return &inMemoryLease{
		locker: l,
		key:    key,
		token:  token,
	}, true, nil
}

func (l *InMemoryLocker) acquire(key string, ttl time.Duration) (string, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	cur, ok := l.keys[key]
	if ok && !cur.isExpired(now) {
		return "", false, nil
	}

	token := strconv.FormatUint(l.nextSeq.Add(1), 10)
	var expiresAt time.Time
	if ttl > 0 {
		expiresAt = now.Add(ttl)
	}
	l.keys[key] = inMemoryEntry{
		token:     token,
		expiresAt: expiresAt,
	}
	return token, true, nil
}

func (l *InMemoryLocker) Unlock(_ context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.keys, key)
	return nil
}

func (l *InMemoryLocker) Renew(_ context.Context, key string, ttl time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	cur, ok := l.keys[key]
	if !ok || cur.isExpired(now) {
		delete(l.keys, key)
		return false, nil
	}

	var expiresAt time.Time
	if ttl > 0 {
		expiresAt = now.Add(ttl)
	}
	cur.expiresAt = expiresAt
	l.keys[key] = cur
	return true, nil
}

// Refresh is kept for backward compatibility and proxies to Renew.
func (l *InMemoryLocker) Refresh(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return l.Renew(ctx, key, ttl)
}

func (l *InMemoryLocker) renewWithToken(key, token string, ttl time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	cur, ok := l.keys[key]
	if !ok || cur.isExpired(now) || cur.token != token {
		if ok && cur.isExpired(now) {
			delete(l.keys, key)
		}
		return false, nil
	}

	var expiresAt time.Time
	if ttl > 0 {
		expiresAt = now.Add(ttl)
	}
	cur.expiresAt = expiresAt
	l.keys[key] = cur
	return true, nil
}

func (l *InMemoryLocker) unlockWithToken(key, token string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	cur, ok := l.keys[key]
	if !ok || cur.token != token {
		return nil
	}
	delete(l.keys, key)
	return nil
}

type inMemoryLease struct {
	locker *InMemoryLocker
	key    string
	token  string
}

func (l *inMemoryLease) Key() string   { return l.key }
func (l *inMemoryLease) Token() string { return l.token }

func (l *inMemoryLease) Renew(_ context.Context, ttl time.Duration) (bool, error) {
	return l.locker.renewWithToken(l.key, l.token, ttl)
}

func (l *inMemoryLease) Unlock(_ context.Context) error {
	return l.locker.unlockWithToken(l.key, l.token)
}
