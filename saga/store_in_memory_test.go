package saga_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/saga"
)

func TestStoreInMemory_CreateLoadSaveAndConflict(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := saga.NewInMemoryStore()

	// Nil guards
	require.Error(t, store.Create(ctx, nil))
	require.Error(t, store.Save(ctx, nil))

	// Load missing
	_, err := store.Load(ctx, "missing")
	require.ErrorIs(t, err, saga.ErrNotFound)

	// Save missing
	require.ErrorIs(t, store.Save(ctx, &saga.Instance{ID: "missing"}), saga.ErrNotFound)

	inst := &saga.Instance{
		ID:       "saga-1",
		Name:     "checkout",
		Status:   saga.StatusPending,
		Input:    map[string]any{"orderId": "o-1"},
		Metadata: map[string]string{"tenant": "acme"},
		Steps:    []saga.StepState{{Index: 0, Name: "step-1", Status: saga.StatusPending, Data: map[string]any{}}},
	}

	require.NoError(t, store.Create(ctx, inst))
	// Duplicate create fails with ErrConflict
	require.ErrorIs(t, store.Create(ctx, inst), saga.ErrConflict)

	loaded1, err := store.Load(ctx, "saga-1")
	require.NoError(t, err)
	loaded2, err := store.Load(ctx, "saga-1")
	require.NoError(t, err)

	// Save loaded1 succeeds and increments Revision
	loaded1.Status = saga.StatusRunning
	require.NoError(t, store.Save(ctx, loaded1))
	require.Equal(t, 1, loaded1.Revision)

	// Save stale loaded2 fails with ErrConflict
	loaded2.Status = saga.StatusCancelled
	require.ErrorIs(t, store.Save(ctx, loaded2), saga.ErrConflict)

	finalInst, err := store.Load(ctx, "saga-1")
	require.NoError(t, err)
	require.Equal(t, saga.StatusRunning, finalInst.Status)
	require.Equal(t, 1, finalInst.Revision)
}

func TestStoreInMemory_DeepCopyIsolation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := saga.NewInMemoryStore()

	inst := &saga.Instance{
		ID:     "saga-deep",
		Name:   "deep",
		Status: saga.StatusPending,
		Input: map[string]any{
			"nested": map[string]any{"k": "v1"},
			"list":   []any{"a", map[string]any{"x": 1}},
			"tags":   []string{"t1"},
			"raw":    []byte("hello"),
			"labels": map[string]string{"env": "prod"},
		},
		Metadata: map[string]string{"trace": "abc"},
		Steps: []saga.StepState{
			{
				Index: 0,
				Name:  "s1",
				Data:  map[string]any{"nested": map[string]any{"step": "initial"}},
			},
		},
	}

	require.NoError(t, store.Create(ctx, inst))

	// Mutate original nested structures after Create.
	inst.Input["nested"].(map[string]any)["k"] = "mutated"
	inst.Input["list"].([]any)[0] = "mutated"
	inst.Input["list"].([]any)[1].(map[string]any)["x"] = 999
	inst.Input["tags"].([]string)[0] = "mutated"
	inst.Input["raw"].([]byte)[0] = 'X'
	inst.Input["labels"].(map[string]string)["env"] = "dev"
	inst.Metadata["trace"] = "mutated"
	inst.Steps[0].Data["nested"].(map[string]any)["step"] = "mutated"

	loaded, err := store.Load(ctx, "saga-deep")
	require.NoError(t, err)
	require.Equal(t, "v1", loaded.Input["nested"].(map[string]any)["k"])
	require.Equal(t, "a", loaded.Input["list"].([]any)[0])
	require.Equal(t, 1, loaded.Input["list"].([]any)[1].(map[string]any)["x"])
	require.Equal(t, "t1", loaded.Input["tags"].([]string)[0])
	require.Equal(t, []byte("hello"), loaded.Input["raw"].([]byte))
	require.Equal(t, "prod", loaded.Input["labels"].(map[string]string)["env"])
	require.Equal(t, "abc", loaded.Metadata["trace"])
	require.Equal(t, "initial", loaded.Steps[0].Data["nested"].(map[string]any)["step"])
}

func TestStoreInMemory_ConcurrentOptimisticLocking(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := saga.NewInMemoryStore()

	require.NoError(t, store.Create(ctx, &saga.Instance{ID: "saga-race", Name: "race", Status: saga.StatusPending}))

	const workers = 10
	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		conflicts atomic.Int32
	)

	// Load the same revision from all goroutines, then race Save.
	snapshots := make([]*saga.Instance, workers)
	for i := range workers {
		snap, err := store.Load(ctx, "saga-race")
		require.NoError(t, err)
		snapshots[i] = snap
	}

	for i := range workers {
		wg.Add(1)
		go func(inst *saga.Instance) {
			defer wg.Done()
			inst.Status = saga.StatusRunning
			err := store.Save(ctx, inst)
			if err == nil {
				succeeded.Add(1)
			} else if err == saga.ErrConflict {
				conflicts.Add(1)
			}
		}(snapshots[i])
	}
	wg.Wait()

	require.Equal(t, int32(1), succeeded.Load())
	require.Equal(t, int32(workers-1), conflicts.Load())
}
