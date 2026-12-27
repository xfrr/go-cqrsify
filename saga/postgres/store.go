package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xfrr/go-cqrsify/saga"
)

var (
	_ saga.Store      = (*Store)(nil)
	_ saga.QueryStore = (*Store)(nil)
)

// DBTX abstracts *sql.DB and *sql.Tx so Store can participate in external transactions (e.g., uow/postgres).
type DBTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// StoreOption configures a PostgreSQL saga Store.
type StoreOption func(*Store)

// WithTableName overrides the default table name ("saga_instances").
func WithTableName(name string) StoreOption {
	return func(s *Store) {
		s.table = sanitizeTableName(name, DefaultInstancesTable)
	}
}

// Store persists saga instances in PostgreSQL with optimistic concurrency control.
type Store struct {
	db    DBTX
	table string
}

// NewStore creates a new PostgreSQL saga Store.
func NewStore(db DBTX, opts ...StoreOption) *Store {
	s := &Store{
		db:    db,
		table: DefaultInstancesTable,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// WithTx returns a shallow copy of Store bound to the provided *sql.Tx.
func (s *Store) WithTx(tx *sql.Tx) *Store {
	return &Store{
		db:    tx,
		table: s.table,
	}
}

// EnsureSchema creates the saga instances table and index if they do not exist.
func (s *Store) EnsureSchema(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, InstancesSchemaSQL(s.table))
	return err
}

func (s *Store) Create(ctx context.Context, inst *saga.Instance) error {
	if inst == nil {
		return errors.New("cannot create nil instance")
	}

	inputJSON, stepsJSON, metaJSON, err := marshalInstancePayloads(inst)
	if err != nil {
		return err
	}

	query := fmt.Sprintf(`
INSERT INTO %s (
	id, name, definition_version, status, current_step, revision, failure_reason,
	input, state, steps, metadata, next_retry_at, wait_correlation_key, wait_deadline, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT (id) DO NOTHING
`, s.table)

	res, err := s.db.ExecContext(ctx, query,
		inst.ID,
		inst.Name,
		inst.DefinitionVersion,
		string(inst.Status),
		inst.Current,
		inst.Revision,
		inst.FailureReason,
		inputJSON,
		stateBytes(inst.State),
		stepsJSON,
		metaJSON,
		nullableTime(inst.NextRetryAt),
		inst.WaitCorrelationKey,
		nullableTime(inst.WaitDeadline),
		inst.CreatedAt,
		inst.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("postgres saga create: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("postgres saga create rows affected: %w", err)
	}
	if affected == 0 {
		return saga.ErrConflict
	}
	return nil
}

func (s *Store) Load(ctx context.Context, id string) (*saga.Instance, error) {
	query := fmt.Sprintf(`
SELECT id, name, definition_version, status, current_step, revision, failure_reason,
       input, state, steps, metadata, next_retry_at, wait_correlation_key, wait_deadline, created_at, updated_at
FROM %s
WHERE id = $1
`, s.table)

	row := s.db.QueryRowContext(ctx, query, id)
	inst, err := scanInstance(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, saga.ErrNotFound
		}
		return nil, fmt.Errorf("postgres saga load: %w", err)
	}
	return inst, nil
}

func (s *Store) Save(ctx context.Context, inst *saga.Instance) error {
	if inst == nil {
		return errors.New("cannot save nil instance")
	}

	inputJSON, stepsJSON, metaJSON, err := marshalInstancePayloads(inst)
	if err != nil {
		return err
	}

	query := fmt.Sprintf(`
UPDATE %s
SET status = $2,
    current_step = $3,
    revision = revision + 1,
    failure_reason = $4,
    input = $5,
    state = $6,
    steps = $7,
    metadata = $8,
    next_retry_at = $9,
    wait_correlation_key = $10,
    wait_deadline = $11,
    updated_at = $12
WHERE id = $1 AND revision = $13
`, s.table)

	res, err := s.db.ExecContext(ctx, query,
		inst.ID,
		string(inst.Status),
		inst.Current,
		inst.FailureReason,
		inputJSON,
		stateBytes(inst.State),
		stepsJSON,
		metaJSON,
		nullableTime(inst.NextRetryAt),
		inst.WaitCorrelationKey,
		nullableTime(inst.WaitDeadline),
		inst.UpdatedAt,
		inst.Revision,
	)
	if err != nil {
		return fmt.Errorf("postgres saga save: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("postgres saga save rows affected: %w", err)
	}
	if affected == 0 {
		existsQuery := fmt.Sprintf(`SELECT 1 FROM %s WHERE id = $1`, s.table)
		var one int
		if checkErr := s.db.QueryRowContext(ctx, existsQuery, inst.ID).Scan(&one); errors.Is(checkErr, sql.ErrNoRows) {
			return saga.ErrNotFound
		} else if checkErr != nil {
			return fmt.Errorf("postgres saga save existence check: %w", checkErr)
		}
		return saga.ErrConflict
	}

	inst.IncrementRevision()
	return nil
}

func (s *Store) List(ctx context.Context, filter saga.ListFilter) ([]*saga.Instance, error) {
	var (
		clauses []string
		args    []any
		argIdx  = 1
	)

	if filter.Name != "" {
		clauses = append(clauses, fmt.Sprintf("name = $%d", argIdx))
		args = append(args, filter.Name)
		argIdx++
	}
	if len(filter.Statuses) > 0 {
		placeholders := make([]string, len(filter.Statuses))
		for i, st := range filter.Statuses {
			placeholders[i] = fmt.Sprintf("$%d", argIdx)
			args = append(args, string(st))
			argIdx++
		}
		clauses = append(clauses, fmt.Sprintf("status IN (%s)", strings.Join(placeholders, ", ")))
	}
	if !filter.UpdatedBefore.IsZero() {
		clauses = append(clauses, fmt.Sprintf("updated_at <= $%d", argIdx))
		args = append(args, filter.UpdatedBefore)
		argIdx++
	}

	var b strings.Builder
	fmt.Fprintf(&b, `SELECT id, name, definition_version, status, current_step, revision, failure_reason, input, state, steps, metadata, next_retry_at, wait_correlation_key, wait_deadline, created_at, updated_at FROM %s`, s.table)
	if len(clauses) > 0 {
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(clauses, " AND "))
	}
	b.WriteString(" ORDER BY updated_at ASC, id ASC")
	if filter.Limit > 0 {
		fmt.Fprintf(&b, " LIMIT $%d", argIdx)
		args = append(args, filter.Limit)
		argIdx++
	}
	if filter.Offset > 0 {
		fmt.Fprintf(&b, " OFFSET $%d", argIdx)
		args = append(args, filter.Offset)
	}

	return s.queryInstances(ctx, b.String(), args...)
}

func (s *Store) FindRecoverable(ctx context.Context, name string, staleBefore time.Time, limit int) ([]*saga.Instance, error) {
	var (
		clauses []string
		args    []any
		argIdx  = 1
	)

	if name != "" {
		clauses = append(clauses, fmt.Sprintf("name = $%d", argIdx))
		args = append(args, name)
		argIdx++
	}

	staleStatuses := fmt.Sprintf("'%s', '%s', '%s', '%s'",
		saga.StatusRunning, saga.StatusCompensating, saga.StatusFailed, saga.StatusCancelled)
	waitingClause := fmt.Sprintf("(status = '%s' AND ((next_retry_at IS NOT NULL AND next_retry_at <= NOW()) OR (wait_deadline IS NOT NULL AND wait_deadline <= NOW())))", saga.StatusWaiting)
	if staleBefore.IsZero() {
		clauses = append(clauses, fmt.Sprintf("(status = '%s' OR %s OR status IN (%s))", saga.StatusPending, waitingClause, staleStatuses))
	} else {
		clauses = append(clauses, fmt.Sprintf("(status = '%s' OR %s OR (status IN (%s) AND updated_at <= $%d))",
			saga.StatusPending, waitingClause, staleStatuses, argIdx))
		args = append(args, staleBefore)
		argIdx++
	}

	var b strings.Builder
	fmt.Fprintf(&b, `SELECT id, name, definition_version, status, current_step, revision, failure_reason, input, state, steps, metadata, next_retry_at, wait_correlation_key, wait_deadline, created_at, updated_at FROM %s WHERE %s ORDER BY updated_at ASC, id ASC`,
		s.table, strings.Join(clauses, " AND "))
	if limit > 0 {
		fmt.Fprintf(&b, " LIMIT $%d", argIdx)
		args = append(args, limit)
	}

	return s.queryInstances(ctx, b.String(), args...)
}

func (s *Store) queryInstances(ctx context.Context, query string, args ...any) ([]*saga.Instance, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("postgres saga query: %w", err)
	}
	defer rows.Close()

	var result []*saga.Instance
	for rows.Next() {
		inst, err := scanInstance(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres saga scan: %w", err)
		}
		result = append(result, inst)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres saga rows: %w", err)
	}
	if result == nil {
		return []*saga.Instance{}, nil
	}
	return result, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanInstance(scanner rowScanner) (*saga.Instance, error) {
	var (
		inst         saga.Instance
		statusStr    string
		inputRaw     []byte
		stateRaw     []byte
		stepsRaw     []byte
		metaRaw      []byte
		nextRetryAt  sql.NullTime
		waitDeadline sql.NullTime
	)

	if err := scanner.Scan(
		&inst.ID,
		&inst.Name,
		&inst.DefinitionVersion,
		&statusStr,
		&inst.Current,
		&inst.Revision,
		&inst.FailureReason,
		&inputRaw,
		&stateRaw,
		&stepsRaw,
		&metaRaw,
		&nextRetryAt,
		&inst.WaitCorrelationKey,
		&waitDeadline,
		&inst.CreatedAt,
		&inst.UpdatedAt,
	); err != nil {
		return nil, err
	}

	inst.Status = saga.Status(statusStr)
	if nextRetryAt.Valid {
		inst.NextRetryAt = nextRetryAt.Time
	}
	if waitDeadline.Valid {
		inst.WaitDeadline = waitDeadline.Time
	}

	if len(inputRaw) > 0 && string(inputRaw) != "null" {
		if err := json.Unmarshal(inputRaw, &inst.Input); err != nil {
			return nil, fmt.Errorf("unmarshal input: %w", err)
		}
	}
	if len(stateRaw) > 0 && string(stateRaw) != "null" {
		inst.State = append(json.RawMessage(nil), stateRaw...)
	}
	if len(stepsRaw) > 0 && string(stepsRaw) != "null" {
		if err := json.Unmarshal(stepsRaw, &inst.Steps); err != nil {
			return nil, fmt.Errorf("unmarshal steps: %w", err)
		}
	}
	if len(metaRaw) > 0 && string(metaRaw) != "null" {
		if err := json.Unmarshal(metaRaw, &inst.Metadata); err != nil {
			return nil, fmt.Errorf("unmarshal metadata: %w", err)
		}
	}

	return &inst, nil
}

func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func stateBytes(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

func marshalInstancePayloads(inst *saga.Instance) ([]byte, []byte, []byte, error) {
	inputJSON, err := json.Marshal(inst.Input)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal input: %w", err)
	}
	stepsJSON, err := json.Marshal(inst.Steps)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal steps: %w", err)
	}
	metaJSON, err := json.Marshal(inst.Metadata)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal metadata: %w", err)
	}
	return inputJSON, stepsJSON, metaJSON, nil
}
