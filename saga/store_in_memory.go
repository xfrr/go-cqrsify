package saga

import (
	"context"
	"errors"
	"maps"
	"sync"
)

var _ Store = (*StoreInMemory)(nil)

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

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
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
