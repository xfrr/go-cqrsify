package lock

import (
	"context"
	"testing"
	"time"
)

func TestInMemoryLockerRenewExistingKey(t *testing.T) {
	t.Parallel()

	l := NewInMemoryLocker()
	ctx := context.Background()

	locked, err := l.TryLock(ctx, "k", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("TryLock returned error: %v", err)
	}
	if !locked {
		t.Fatalf("TryLock did not lock key")
	}

	renewed, err := l.Renew(ctx, "k", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("Renew returned error: %v", err)
	}
	if !renewed {
		t.Fatalf("Renew returned false for existing key")
	}
}

func TestInMemoryLockerRenewMissingKey(t *testing.T) {
	t.Parallel()

	l := NewInMemoryLocker()
	renewed, err := l.Renew(context.Background(), "missing", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("Renew returned error: %v", err)
	}
	if renewed {
		t.Fatalf("Renew returned true for missing key")
	}
}

func TestInMemoryLockerRefreshCompatibilityAlias(t *testing.T) {
	t.Parallel()

	l := NewInMemoryLocker()
	ctx := context.Background()
	locked, err := l.TryLock(ctx, "k", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("TryLock returned error: %v", err)
	}
	if !locked {
		t.Fatalf("TryLock did not lock key")
	}

	refreshed, err := l.Refresh(ctx, "k", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("Refresh returned error: %v", err)
	}
	if !refreshed {
		t.Fatalf("Refresh returned false for existing key")
	}
}

func TestInMemoryLockerNoExpirationWhenTTLZero(t *testing.T) {
	t.Parallel()

	l := NewInMemoryLocker()
	ctx := context.Background()

	locked, err := l.TryLock(ctx, "no-ttl", 0)
	if err != nil || !locked {
		t.Fatalf("expected lock acquired, got locked=%v err=%v", locked, err)
	}

	// Second acquisition must fail because TTL=0 does not expire.
	locked2, err := l.TryLock(ctx, "no-ttl", 0)
	if err != nil || locked2 {
		t.Fatalf("expected second lock to fail, got locked=%v err=%v", locked2, err)
	}

	if err := l.Unlock(ctx, "no-ttl"); err != nil {
		t.Fatalf("Unlock returned error: %v", err)
	}

	locked3, err := l.TryLock(ctx, "no-ttl", 0)
	if err != nil || !locked3 {
		t.Fatalf("expected lock re-acquired after unlock, got locked=%v err=%v", locked3, err)
	}
}

func TestInMemoryLockerLeaseFencingPreventsCrossOwnerUnlockAndRenew(t *testing.T) {
	t.Parallel()

	l := NewInMemoryLocker()
	ctx := context.Background()

	lease1, ok, err := l.AcquireLease(ctx, "res", 15*time.Millisecond)
	if err != nil || !ok {
		t.Fatalf("AcquireLease 1 failed: ok=%v err=%v", ok, err)
	}
	if lease1.Key() != "res" || lease1.Token() == "" {
		t.Fatalf("unexpected lease metadata: key=%q token=%q", lease1.Key(), lease1.Token())
	}

	// While lease1 is active, lease2 cannot acquire.
	if _, ok2, err2 := l.AcquireLease(ctx, "res", 50*time.Millisecond); err2 != nil || ok2 {
		t.Fatalf("expected second AcquireLease to fail while locked, got ok=%v err=%v", ok2, err2)
	}

	// Wait for lease1 to expire.
	time.Sleep(25 * time.Millisecond)

	// Expired lease1 cannot renew.
	if renewed, err := lease1.Renew(ctx, 50*time.Millisecond); err != nil || renewed {
		t.Fatalf("expected expired lease1 renew to fail, got renewed=%v err=%v", renewed, err)
	}

	// New owner acquires lease2.
	lease2, ok, err := l.AcquireLease(ctx, "res", 100*time.Millisecond)
	if err != nil || !ok {
		t.Fatalf("AcquireLease 2 failed: ok=%v err=%v", ok, err)
	}
	if lease2.Token() == lease1.Token() {
		t.Fatalf("expected distinct fencing tokens, both were %q", lease1.Token())
	}

	// Old owner unlocking lease1 must NOT release lease2.
	if err := lease1.Unlock(ctx); err != nil {
		t.Fatalf("lease1.Unlock returned error: %v", err)
	}

	// lease2 must still be able to renew and hold the key.
	if renewed, err := lease2.Renew(ctx, 100*time.Millisecond); err != nil || !renewed {
		t.Fatalf("expected lease2 to remain valid after stale lease1 unlock, got renewed=%v err=%v", renewed, err)
	}

	// lease2 unlocks cleanly.
	if err := lease2.Unlock(ctx); err != nil {
		t.Fatalf("lease2.Unlock returned error: %v", err)
	}

	// Key is now free.
	lease3, ok, err := l.AcquireLease(ctx, "res", 50*time.Millisecond)
	if err != nil || !ok || lease3 == nil {
		t.Fatalf("expected key free after lease2 unlock, got ok=%v err=%v", ok, err)
	}
}
