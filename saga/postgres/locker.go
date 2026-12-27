package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/xfrr/go-cqrsify/pkg/lock"
)

var (
	_ lock.Locker      = (*Locker)(nil)
	_ lock.Renewer     = (*Locker)(nil)
	_ lock.LeaseLocker = (*Locker)(nil)
)

// LockerOption configures a PostgreSQL distributed Locker.
type LockerOption func(*Locker)

// WithLocksTableName overrides the default locks table name ("saga_locks").
func WithLocksTableName(name string) LockerOption {
	return func(l *Locker) {
		l.table = sanitizeTableName(name, DefaultLocksTable)
	}
}

// WithClock overrides the time source used to evaluate lock expiration.
func WithClock(nowFn func() time.Time) LockerOption {
	return func(l *Locker) {
		if nowFn != nil {
			l.nowFn = nowFn
		}
	}
}

// Locker provides distributed, lease-fenced locking backed by a PostgreSQL table.
type Locker struct {
	db    DBTX
	table string
	nowFn func() time.Time
}

// NewLocker creates a new PostgreSQL distributed Locker.
func NewLocker(db DBTX, opts ...LockerOption) *Locker {
	l := &Locker{
		db:    db,
		table: DefaultLocksTable,
		nowFn: time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	return l
}

// EnsureSchema creates the locks table and index if they do not exist.
func (l *Locker) EnsureSchema(ctx context.Context) error {
	_, err := l.db.ExecContext(ctx, LocksSchemaSQL(l.table))
	return err
}

func (l *Locker) TryLock(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	_, ok, err := l.AcquireLease(ctx, key, ttl)
	return ok, err
}

func (l *Locker) AcquireLease(ctx context.Context, key string, ttl time.Duration) (lock.Lease, bool, error) {
	token, err := generateFenceToken()
	if err != nil {
		return nil, false, err
	}

	now := l.nowFn().UTC()
	var expiresAt any
	if ttl > 0 {
		expiresAt = now.Add(ttl)
	}

	query := fmt.Sprintf(`
INSERT INTO %s (lock_key, owner_token, expires_at)
VALUES ($1, $2, $3)
ON CONFLICT (lock_key) DO UPDATE
SET owner_token = EXCLUDED.owner_token,
    expires_at  = EXCLUDED.expires_at
WHERE %s.expires_at IS NOT NULL AND %s.expires_at <= $4
`, l.table, l.table, l.table)

	res, err := l.db.ExecContext(ctx, query, key, token, expiresAt, now)
	if err != nil {
		return nil, false, fmt.Errorf("postgres locker acquire: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return nil, false, fmt.Errorf("postgres locker acquire rows affected: %w", err)
	}
	if affected == 0 {
		return nil, false, nil
	}

	return &pgLease{
		locker: l,
		key:    key,
		token:  token,
	}, true, nil
}

func (l *Locker) Renew(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	now := l.nowFn().UTC()
	var expiresAt any
	if ttl > 0 {
		expiresAt = now.Add(ttl)
	}

	query := fmt.Sprintf(`
UPDATE %s
SET expires_at = $1
WHERE lock_key = $2 AND (expires_at IS NULL OR expires_at > $3)
`, l.table)

	res, err := l.db.ExecContext(ctx, query, expiresAt, key, now)
	if err != nil {
		return false, fmt.Errorf("postgres locker renew: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("postgres locker renew rows affected: %w", err)
	}
	return affected > 0, nil
}

func (l *Locker) Unlock(ctx context.Context, key string) error {
	query := fmt.Sprintf(`DELETE FROM %s WHERE lock_key = $1`, l.table)
	_, err := l.db.ExecContext(ctx, query, key)
	if err != nil {
		return fmt.Errorf("postgres locker unlock: %w", err)
	}
	return nil
}

func (l *Locker) renewWithToken(ctx context.Context, key, token string, ttl time.Duration) (bool, error) {
	now := l.nowFn().UTC()
	var expiresAt any
	if ttl > 0 {
		expiresAt = now.Add(ttl)
	}

	query := fmt.Sprintf(`
UPDATE %s
SET expires_at = $1
WHERE lock_key = $2 AND owner_token = $3 AND (expires_at IS NULL OR expires_at > $4)
`, l.table)

	res, err := l.db.ExecContext(ctx, query, expiresAt, key, token, now)
	if err != nil {
		return false, fmt.Errorf("postgres lease renew: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("postgres lease renew rows affected: %w", err)
	}
	return affected > 0, nil
}

func (l *Locker) unlockWithToken(ctx context.Context, key, token string) error {
	query := fmt.Sprintf(`DELETE FROM %s WHERE lock_key = $1 AND owner_token = $2`, l.table)
	_, err := l.db.ExecContext(ctx, query, key, token)
	if err != nil {
		return fmt.Errorf("postgres lease unlock: %w", err)
	}
	return nil
}

type pgLease struct {
	locker *Locker
	key    string
	token  string
}

func (p *pgLease) Key() string   { return p.key }
func (p *pgLease) Token() string { return p.token }

func (p *pgLease) Renew(ctx context.Context, ttl time.Duration) (bool, error) {
	return p.locker.renewWithToken(ctx, p.key, p.token, ttl)
}

func (p *pgLease) Unlock(ctx context.Context) error {
	return p.locker.unlockWithToken(ctx, p.key, p.token)
}

func generateFenceToken() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate fence token: %w", err)
	}
	return hex.EncodeToString(buf[:]), nil
}
