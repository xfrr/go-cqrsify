package domainpolicy

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrPolicyNotFound is returned when a requested policy is not registered in the engine.
var ErrPolicyNotFound = errors.New("policy not found")

// PolicyEngine manages and evaluates policies.
type PolicyEngine[T any] struct {
	mu       sync.RWMutex
	policies map[string]Policy[T]
	order    []string
}

// NewPolicyEngine creates a new policy engine.
func NewPolicyEngine[T any]() *PolicyEngine[T] {
	return &PolicyEngine[T]{
		policies: make(map[string]Policy[T]),
	}
}

// Register registers a new policy. Nil policies are ignored.
func (pe *PolicyEngine[T]) Register(policy Policy[T]) {
	if policy == nil {
		return
	}

	pe.mu.Lock()
	defer pe.mu.Unlock()

	name := policy.Name()
	if _, exists := pe.policies[name]; !exists {
		pe.order = append(pe.order, name)
	}
	pe.policies[name] = policy
}

// Evaluate evaluates a specific policy by name.
func (pe *PolicyEngine[T]) Evaluate(ctx context.Context, policyName string, subject T) (Result, error) {
	pe.mu.RLock()
	policy, exists := pe.policies[policyName]
	pe.mu.RUnlock()

	if !exists {
		return Result{}, fmt.Errorf("policy '%s' not found: %w", policyName, ErrPolicyNotFound)
	}
	return policy.Evaluate(ctx, subject), nil
}

// EvaluateAll evaluates all registered policies with AND logic in registration order.
func (pe *PolicyEngine[T]) EvaluateAll(ctx context.Context, subject T) Result {
	pe.mu.RLock()
	if len(pe.order) == 0 {
		pe.mu.RUnlock()
		return Allow("No policies registered")
	}

	policies := make([]Policy[T], 0, len(pe.order))
	for _, name := range pe.order {
		policies = append(policies, pe.policies[name])
	}
	pe.mu.RUnlock()

	composite := NewCompositePolicy("all-policies", AND, policies...)
	return composite.Evaluate(ctx, subject)
}

// GetPolicyNames returns all registered policy names in registration order.
func (pe *PolicyEngine[T]) GetPolicyNames() []string {
	pe.mu.RLock()
	defer pe.mu.RUnlock()

	names := make([]string, len(pe.order))
	copy(names, pe.order)
	return names
}
