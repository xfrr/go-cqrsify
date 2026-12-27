package saga

import (
	"errors"
	"fmt"
	"sync"

	"github.com/xfrr/go-cqrsify/pkg/lock"
)

var (
	ErrDefinitionAlreadyRegistered = errors.New("saga definition version already registered")
	ErrDefinitionNotFound          = errors.New("saga definition not found in registry")
)

type definitionKey struct {
	name    string
	version int
}

// Registry stores versioned saga definitions so in-flight instances can always be
// resumed with the exact definition version they were started with.
type Registry struct {
	mu   sync.RWMutex
	defs map[definitionKey]*Definition
}

// NewRegistry creates an empty versioned definition Registry.
func NewRegistry() *Registry {
	return &Registry{
		defs: map[definitionKey]*Definition{},
	}
}

// Register validates and registers a saga Definition under its (Name, Version) pair.
func (r *Registry) Register(def *Definition) error {
	if err := def.Validate(); err != nil {
		return err
	}

	key := definitionKey{name: def.Name, version: def.Version}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.defs[key]; exists {
		return fmt.Errorf("%w: %s v%d", ErrDefinitionAlreadyRegistered, def.Name, def.Version)
	}
	r.defs[key] = def
	return nil
}

// Get retrieves the exact definition registered for (name, version).
func (r *Registry) Get(name string, version int) (*Definition, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	def, ok := r.defs[definitionKey{name: name, version: version}]
	return def, ok
}

// Latest retrieves the highest-versioned definition registered for name.
func (r *Registry) Latest(name string) (*Definition, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var (
		best  *Definition
		found bool
	)
	for k, def := range r.defs {
		if k.name != name {
			continue
		}
		if !found || k.version > best.Version {
			best = def
			found = true
		}
	}
	return best, found
}

// CoordinatorFor resolves the exact definition version for inst and constructs a Coordinator.
func (r *Registry) CoordinatorFor(
	inst *Instance,
	store Store,
	locker lock.Locker,
	cfg CoordinatorConfig,
) (*Coordinator, error) {
	if inst == nil {
		return nil, ErrNotFound
	}
	def, ok := r.Get(inst.Name, inst.DefinitionVersion)
	if !ok {
		return nil, fmt.Errorf("%w: %s v%d", ErrDefinitionNotFound, inst.Name, inst.DefinitionVersion)
	}
	coord := NewCoordinator(def, store, locker, cfg)
	if err := coord.Validate(); err != nil {
		return nil, err
	}
	return coord, nil
}
