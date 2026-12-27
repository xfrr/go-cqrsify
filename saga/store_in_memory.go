package saga

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"sync"
	"time"
)

var (
	_ Store      = (*StoreInMemory)(nil)
	_ QueryStore = (*StoreInMemory)(nil)
)

type StoreInMemory struct {
	mu   sync.RWMutex
	data map[string]Instance
}

func NewInMemoryStore() *StoreInMemory {
	return &StoreInMemory{data: map[string]Instance{}}
}

func (m *StoreInMemory) Create(_ context.Context, s *Instance) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s == nil {
		return errors.New("cannot create nil instance")
	}

	if _, ok := m.data[s.ID]; ok {
		return ErrConflict
	}

	m.data[s.ID] = cloneInstance(*s)
	return nil
}

func (m *StoreInMemory) Load(_ context.Context, id string) (*Instance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.data[id]
	if !ok {
		return nil, ErrNotFound
	}

	cloned := cloneInstance(v)
	return &cloned, nil
}

func (m *StoreInMemory) Save(_ context.Context, s *Instance) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s == nil {
		return errors.New("cannot save nil instance")
	}

	cur, ok := m.data[s.ID]
	if !ok {
		return ErrNotFound
	}
	// optimistic concurrency: revision must match
	if s.Revision != cur.Revision {
		return ErrConflict
	}
	s.IncrementRevision()
	m.data[s.ID] = cloneInstance(*s)
	return nil
}

func (m *StoreInMemory) List(_ context.Context, filter ListFilter) ([]*Instance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	matches := make([]*Instance, 0, len(m.data))
	for _, inst := range m.data {
		if filter.Name != "" && inst.Name != filter.Name {
			continue
		}
		if len(filter.Statuses) > 0 && !slices.Contains(filter.Statuses, inst.Status) {
			continue
		}
		if !filter.UpdatedBefore.IsZero() && inst.UpdatedAt.After(filter.UpdatedBefore) {
			continue
		}
		cp := cloneInstance(inst)
		matches = append(matches, &cp)
	}

	sortInstancesOldestFirst(matches)

	if filter.Offset > 0 {
		if filter.Offset >= len(matches) {
			return []*Instance{}, nil
		}
		matches = matches[filter.Offset:]
	}
	if filter.Limit > 0 && len(matches) > filter.Limit {
		matches = matches[:filter.Limit]
	}
	return matches, nil
}

func (m *StoreInMemory) FindRecoverable(_ context.Context, name string, staleBefore time.Time, limit int) ([]*Instance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	matches := make([]*Instance, 0)
	for _, inst := range m.data {
		if name != "" && inst.Name != name {
			continue
		}
		switch inst.Status {
		case StatusPending:
			// Pending sagas are immediately eligible.
		case StatusWaiting:
			// Waiting sagas are eligible once a deferred retry is due or a wait deadline has expired.
			// Use staleBefore as reference if zero is not set; check against time.Now() as fallback
			// when callers pass staleBefore = now - staleAfter (so check <= now via !after).
			dueRetry := !inst.NextRetryAt.IsZero() && (staleBefore.IsZero() || !inst.NextRetryAt.After(time.Now()))
			expiredWait := !inst.WaitDeadline.IsZero() && (staleBefore.IsZero() || !inst.WaitDeadline.After(time.Now()))
			if !dueRetry && !expiredWait {
				continue
			}
		case StatusRunning, StatusCompensating, StatusFailed, StatusCancelled:
			if !staleBefore.IsZero() && inst.UpdatedAt.After(staleBefore) {
				continue
			}
		default:
			continue
		}
		cp := cloneInstance(inst)
		matches = append(matches, &cp)
	}

	sortInstancesOldestFirst(matches)

	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, nil
}

func sortInstancesOldestFirst(list []*Instance) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].UpdatedAt.Equal(list[j].UpdatedAt) {
			return list[i].ID < list[j].ID
		}
		return list[i].UpdatedAt.Before(list[j].UpdatedAt)
	})
}

func cloneInstance(in Instance) Instance {
	out := in
	out.Steps = make([]StepState, len(in.Steps))
	for i := range in.Steps {
		ss := in.Steps[i]
		cp := ss
		cp.Data = cloneAnyMap(ss.Data)
		out.Steps[i] = cp
	}
	out.Input = cloneAnyMap(in.Input)
	if in.State != nil {
		out.State = make([]byte, len(in.State))
		copy(out.State, in.State)
	}
	out.Metadata = cloneStringMap(in.Metadata)
	return out
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}

func cloneValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneAnyMap(tv)
	case map[string]string:
		return cloneStringMap(tv)
	case []any:
		if tv == nil {
			return nil
		}
		out := make([]any, len(tv))
		for i, elem := range tv {
			out[i] = cloneValue(elem)
		}
		return out
	case []string:
		if tv == nil {
			return nil
		}
		out := make([]string, len(tv))
		copy(out, tv)
		return out
	case []byte:
		if tv == nil {
			return nil
		}
		out := make([]byte, len(tv))
		copy(out, tv)
		return out
	default:
		return v
	}
}
