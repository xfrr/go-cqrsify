package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xfrr/go-cqrsify/saga"
)

// fakePGDriver is a minimal in-memory database/sql/driver that emulates the exact
// PostgreSQL statements executed by Store and Locker, allowing full end-to-end tests
// through *sql.DB and *sql.Tx without external dependencies.
type fakePGState struct {
	mu        sync.Mutex
	schemaSQL []string
	instances map[string]*fakeInstanceRow
	locks     map[string]*fakeLockRow
}

type fakeInstanceRow struct {
	id                 string
	name               string
	definitionVersion  int64
	status             string
	currentStep        int64
	revision           int64
	failureReason      string
	input              []byte
	state              []byte
	steps              []byte
	metadata           []byte
	nextRetryAt        any
	waitCorrelationKey string
	waitDeadline       any
	createdAt          time.Time
	updatedAt          time.Time
}

type fakeLockRow struct {
	key        string
	ownerToken string
	expiresAt  *time.Time
}

type fakePGDriver struct {
	state *fakePGState
}

func newFakePGDB(t *testing.T) (*sql.DB, *fakePGState) {
	t.Helper()
	st := &fakePGState{
		instances: map[string]*fakeInstanceRow{},
		locks:     map[string]*fakeLockRow{},
	}
	db := sql.OpenDB(&fakePGConnector{driver: &fakePGDriver{state: st}})
	t.Cleanup(func() { _ = db.Close() })
	return db, st
}

type fakePGConnector struct{ driver *fakePGDriver }

func (c *fakePGConnector) Connect(_ context.Context) (driver.Conn, error) {
	return &fakePGConn{state: c.driver.state}, nil
}
func (c *fakePGConnector) Driver() driver.Driver { return c.driver }

func (d *fakePGDriver) Open(_ string) (driver.Conn, error) {
	return &fakePGConn{state: d.state}, nil
}

type fakePGConn struct{ state *fakePGState }

func (c *fakePGConn) Prepare(_ string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (c *fakePGConn) Close() error                          { return nil }
func (c *fakePGConn) Begin() (driver.Tx, error)             { return &fakePGTx{}, nil }
func (c *fakePGConn) BeginTx(_ context.Context, _ driver.TxOptions) (driver.Tx, error) {
	return &fakePGTx{}, nil
}

type fakePGTx struct{}

func (t *fakePGTx) Commit() error   { return nil }
func (t *fakePGTx) Rollback() error { return nil }

func (c *fakePGConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	q := strings.TrimSpace(query)
	switch {
	case strings.HasPrefix(q, "CREATE TABLE"):
		c.state.schemaSQL = append(c.state.schemaSQL, q)
		return driver.RowsAffected(0), nil

	case strings.HasPrefix(q, "INSERT INTO") && strings.Contains(q, "ON CONFLICT (id) DO NOTHING"):
		id := args[0].Value.(string)
		if _, exists := c.state.instances[id]; exists {
			return driver.RowsAffected(0), nil
		}
		var stateBytes []byte
		if args[8].Value != nil {
			stateBytes = cloneBytes(args[8].Value.([]byte))
		}
		c.state.instances[id] = &fakeInstanceRow{
			id:                 id,
			name:               args[1].Value.(string),
			definitionVersion:  args[2].Value.(int64),
			status:             args[3].Value.(string),
			currentStep:        args[4].Value.(int64),
			revision:           args[5].Value.(int64),
			failureReason:      args[6].Value.(string),
			input:              cloneBytes(args[7].Value.([]byte)),
			state:              stateBytes,
			steps:              cloneBytes(args[9].Value.([]byte)),
			metadata:           cloneBytes(args[10].Value.([]byte)),
			nextRetryAt:        args[11].Value,
			waitCorrelationKey: args[12].Value.(string),
			waitDeadline:       args[13].Value,
			createdAt:          args[14].Value.(time.Time),
			updatedAt:          args[15].Value.(time.Time),
		}
		return driver.RowsAffected(1), nil

	case strings.HasPrefix(q, "UPDATE") && strings.Contains(q, "revision = revision + 1"):
		id := args[0].Value.(string)
		expectedRev := args[12].Value.(int64)
		row, ok := c.state.instances[id]
		if !ok || row.revision != expectedRev {
			return driver.RowsAffected(0), nil
		}
		var stateBytes []byte
		if args[5].Value != nil {
			stateBytes = cloneBytes(args[5].Value.([]byte))
		}
		row.status = args[1].Value.(string)
		row.currentStep = args[2].Value.(int64)
		row.revision++
		row.failureReason = args[3].Value.(string)
		row.input = cloneBytes(args[4].Value.([]byte))
		row.state = stateBytes
		row.steps = cloneBytes(args[6].Value.([]byte))
		row.metadata = cloneBytes(args[7].Value.([]byte))
		row.nextRetryAt = args[8].Value
		row.waitCorrelationKey = args[9].Value.(string)
		row.waitDeadline = args[10].Value
		row.updatedAt = args[11].Value.(time.Time)
		return driver.RowsAffected(1), nil

	case strings.HasPrefix(q, "INSERT INTO") && strings.Contains(q, "ON CONFLICT (lock_key) DO UPDATE"):
		key := args[0].Value.(string)
		token := args[1].Value.(string)
		var exp *time.Time
		if args[2].Value != nil {
			tm := args[2].Value.(time.Time)
			exp = &tm
		}
		now := args[3].Value.(time.Time)
		if cur, ok := c.state.locks[key]; ok {
			if cur.expiresAt == nil || cur.expiresAt.After(now) {
				return driver.RowsAffected(0), nil
			}
		}
		c.state.locks[key] = &fakeLockRow{key: key, ownerToken: token, expiresAt: exp}
		return driver.RowsAffected(1), nil

	case strings.HasPrefix(q, "UPDATE") && strings.Contains(q, "owner_token = $3"):
		var exp *time.Time
		if args[0].Value != nil {
			tm := args[0].Value.(time.Time)
			exp = &tm
		}
		key := args[1].Value.(string)
		token := args[2].Value.(string)
		now := args[3].Value.(time.Time)
		cur, ok := c.state.locks[key]
		if !ok || cur.ownerToken != token || (cur.expiresAt != nil && !cur.expiresAt.After(now)) {
			return driver.RowsAffected(0), nil
		}
		cur.expiresAt = exp
		return driver.RowsAffected(1), nil

	case strings.HasPrefix(q, "UPDATE") && strings.Contains(q, "WHERE lock_key = $2"):
		var exp *time.Time
		if args[0].Value != nil {
			tm := args[0].Value.(time.Time)
			exp = &tm
		}
		key := args[1].Value.(string)
		now := args[2].Value.(time.Time)
		cur, ok := c.state.locks[key]
		if !ok || (cur.expiresAt != nil && !cur.expiresAt.After(now)) {
			return driver.RowsAffected(0), nil
		}
		cur.expiresAt = exp
		return driver.RowsAffected(1), nil

	case strings.HasPrefix(q, "DELETE FROM") && strings.Contains(q, "owner_token = $2"):
		key := args[0].Value.(string)
		token := args[1].Value.(string)
		if cur, ok := c.state.locks[key]; ok && cur.ownerToken == token {
			delete(c.state.locks, key)
			return driver.RowsAffected(1), nil
		}
		return driver.RowsAffected(0), nil

	case strings.HasPrefix(q, "DELETE FROM") && strings.Contains(q, "WHERE lock_key = $1"):
		key := args[0].Value.(string)
		if _, ok := c.state.locks[key]; ok {
			delete(c.state.locks, key)
			return driver.RowsAffected(1), nil
		}
		return driver.RowsAffected(0), nil
	}

	return nil, errors.New("unsupported exec query: " + q)
}

func (c *fakePGConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	q := strings.TrimSpace(query)
	switch {
	case strings.HasPrefix(q, "SELECT 1 FROM"):
		id := args[0].Value.(string)
		if _, ok := c.state.instances[id]; !ok {
			return &fakeRows{cols: []string{"one"}}, nil
		}
		return &fakeRows{cols: []string{"one"}, data: [][]driver.Value{{int64(1)}}}, nil

	case strings.Contains(q, "WHERE id = $1"):
		id := args[0].Value.(string)
		row, ok := c.state.instances[id]
		if !ok {
			return &fakeRows{cols: instanceCols}, nil
		}
		return &fakeRows{cols: instanceCols, data: [][]driver.Value{instanceRowValues(row)}}, nil

	case strings.Contains(q, "ORDER BY updated_at ASC, id ASC"):
		var rows []*fakeInstanceRow
		for _, r := range c.state.instances {
			rows = append(rows, r)
		}
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].updatedAt.Equal(rows[j].updatedAt) {
				return rows[i].id < rows[j].id
			}
			return rows[i].updatedAt.Before(rows[j].updatedAt)
		})
		// Filter by name if present as first arg
		argIdx := 0
		if strings.Contains(q, "name = $1") {
			name := args[0].Value.(string)
			argIdx++
			filtered := rows[:0]
			for _, r := range rows {
				if r.name == name {
					filtered = append(filtered, r)
				}
			}
			rows = filtered
		}
		// Filter recoverable query if it has PENDING/updated_at <=
		if strings.Contains(q, "status = 'PENDING'") {
			var staleBefore time.Time
			if strings.Contains(q, "updated_at <=") {
				staleBefore = args[argIdx].Value.(time.Time)
				argIdx++
			}
			filtered := rows[:0]
			for _, r := range rows {
				switch saga.Status(r.status) {
				case saga.StatusPending:
					filtered = append(filtered, r)
				case saga.StatusRunning, saga.StatusCompensating, saga.StatusFailed, saga.StatusCancelled:
					if staleBefore.IsZero() || !r.updatedAt.After(staleBefore) {
						filtered = append(filtered, r)
					}
				}
			}
			rows = filtered
		}
		data := make([][]driver.Value, 0, len(rows))
		for _, r := range rows {
			data = append(data, instanceRowValues(r))
		}
		return &fakeRows{cols: instanceCols, data: data}, nil
	}

	return nil, errors.New("unsupported query: " + q)
}

var instanceCols = []string{
	"id", "name", "definition_version", "status", "current_step", "revision", "failure_reason",
	"input", "state", "steps", "metadata", "next_retry_at", "wait_correlation_key", "wait_deadline", "created_at", "updated_at",
}

func instanceRowValues(r *fakeInstanceRow) []driver.Value {
	return []driver.Value{
		r.id, r.name, r.definitionVersion, r.status, r.currentStep, r.revision, r.failureReason,
		cloneBytes(r.input), cloneBytes(r.state), cloneBytes(r.steps), cloneBytes(r.metadata),
		r.nextRetryAt, r.waitCorrelationKey, r.waitDeadline,
		r.createdAt, r.updatedAt,
	}
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

type fakeRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func TestPostgresStore_CRUDOptimisticLockAndQueries(t *testing.T) {
	t.Parallel()

	db, st := newFakePGDB(t)
	store := NewStore(db, WithTableName("public.saga_instances"))
	ctx := context.Background()

	if err := store.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema failed: %v", err)
	}
	if len(st.schemaSQL) != 1 || !strings.Contains(st.schemaSQL[0], "public.saga_instances") {
		t.Fatalf("expected schema DDL for public.saga_instances, got %v", st.schemaSQL)
	}

	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	inst := &saga.Instance{
		ID:                "saga-1",
		Name:              "checkout",
		DefinitionVersion: 2,
		Status:            saga.StatusPending,
		Input:             map[string]any{"orderId": "o-1"},
		State:             []byte(`{"amount":2599}`),
		Metadata:          map[string]string{"tenant": "acme"},
		CreatedAt:         now,
		UpdatedAt:         now,
		Steps: []saga.StepState{
			{Index: 0, Name: "reserve", Status: saga.StatusPending, Data: map[string]any{"k": "v"}},
		},
	}

	if err := store.Create(ctx, inst); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := store.Create(ctx, inst); !errors.Is(err, saga.ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate create, got %v", err)
	}

	loaded, err := store.Load(ctx, "saga-1")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Name != "checkout" || loaded.DefinitionVersion != 2 || string(loaded.State) != `{"amount":2599}` || loaded.Metadata["tenant"] != "acme" || len(loaded.Steps) != 1 {
		t.Fatalf("unexpected loaded instance: %+v", loaded)
	}

	if _, err := store.Load(ctx, "missing"); !errors.Is(err, saga.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Optimistic locking: save loaded succeeds, stale copy fails with ErrConflict
	stale, _ := store.Load(ctx, "saga-1")
	loaded.Status = saga.StatusRunning
	loaded.UpdatedAt = now.Add(time.Minute)
	if err := store.Save(ctx, loaded); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if loaded.Revision != 1 {
		t.Fatalf("expected revision 1, got %d", loaded.Revision)
	}
	if err := store.Save(ctx, stale); !errors.Is(err, saga.ErrConflict) {
		t.Fatalf("expected ErrConflict for stale revision, got %v", err)
	}
	if err := store.Save(ctx, &saga.Instance{ID: "missing"}); !errors.Is(err, saga.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing save, got %v", err)
	}

	// WithTx works cleanly
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx failed: %v", err)
	}
	txStore := store.WithTx(tx)
	inst2 := &saga.Instance{
		ID:        "saga-2",
		Name:      "checkout",
		Status:    saga.StatusPending,
		CreatedAt: now,
		UpdatedAt: now.Add(2 * time.Minute),
	}
	if err := txStore.Create(ctx, inst2); err != nil {
		t.Fatalf("txStore.Create failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("tx.Commit failed: %v", err)
	}

	// List & FindRecoverable
	all, err := store.List(ctx, saga.ListFilter{Name: "checkout"})
	if err != nil || len(all) != 2 {
		t.Fatalf("List failed: len=%d err=%v", len(all), err)
	}
	rec, err := store.FindRecoverable(ctx, "checkout", now.Add(30*time.Second), 10)
	if err != nil {
		t.Fatalf("FindRecoverable failed: %v", err)
	}
	// saga-1 is RUNNING at now+1m (fresh, not stale), saga-2 is PENDING (eligible).
	if len(rec) != 1 || rec[0].ID != "saga-2" {
		t.Fatalf("expected only saga-2 recoverable, got %+v", rec)
	}
}

func TestPostgresLocker_FencingAndExpiry(t *testing.T) {
	t.Parallel()

	db, _ := newFakePGDB(t)
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	locker := NewLocker(db, WithLocksTableName("saga_locks"), WithClock(func() time.Time { return now }))
	ctx := context.Background()

	if err := locker.EnsureSchema(ctx); err != nil {
		t.Fatalf("EnsureSchema failed: %v", err)
	}

	lease1, ok, err := locker.AcquireLease(ctx, "saga:1", 10*time.Second)
	if err != nil || !ok {
		t.Fatalf("AcquireLease 1 failed: ok=%v err=%v", ok, err)
	}

	// Cannot acquire while active
	if _, ok2, err2 := locker.AcquireLease(ctx, "saga:1", 10*time.Second); err2 != nil || ok2 {
		t.Fatalf("expected AcquireLease 2 to fail while locked, got ok=%v err=%v", ok2, err2)
	}

	// Renew succeeds for owner
	if renewed, err := lease1.Renew(ctx, 10*time.Second); err != nil || !renewed {
		t.Fatalf("lease1.Renew failed: renewed=%v err=%v", renewed, err)
	}

	// Advance clock past expiration
	now = now.Add(15 * time.Second)

	// New worker acquires expired lock
	lease2, ok, err := locker.AcquireLease(ctx, "saga:1", 10*time.Second)
	if err != nil || !ok {
		t.Fatalf("AcquireLease 2 after expiry failed: ok=%v err=%v", ok, err)
	}

	// Stale lease1 cannot renew or unlock lease2
	if renewed, err := lease1.Renew(ctx, 10*time.Second); err != nil || renewed {
		t.Fatalf("expected stale lease1 renew to fail, got renewed=%v err=%v", renewed, err)
	}
	if err := lease1.Unlock(ctx); err != nil {
		t.Fatalf("lease1.Unlock failed: %v", err)
	}
	if renewed, err := lease2.Renew(ctx, 10*time.Second); err != nil || !renewed {
		t.Fatalf("expected lease2 to remain valid after stale lease1 unlock, got renewed=%v err=%v", renewed, err)
	}

	// Unlock lease2 frees key
	if err := lease2.Unlock(ctx); err != nil {
		t.Fatalf("lease2.Unlock failed: %v", err)
	}
	if ok, err := locker.TryLock(ctx, "saga:1", 0); err != nil || !ok {
		t.Fatalf("expected TryLock to succeed after unlock, got ok=%v err=%v", ok, err)
	}
}
