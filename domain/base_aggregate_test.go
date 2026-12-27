package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xfrr/go-cqrsify/domain"
)

func TestBase(t *testing.T) {
	t.Run("it should create a new base aggregate", func(t *testing.T) {
		base := domain.NewAggregate("test-id", "test-name")
		require.NotNil(t, base)

		assert.Equal(t, "test-id", base.AggregateID())
		assert.Equal(t, "test-name", base.AggregateName())
		assert.Empty(t, base.AggregateEvents())
		assert.Equal(t, domain.AggregateVersion(0), base.AggregateVersion())
		assert.NotNil(t, base.Any())
	})

	t.Run("it should record a event", func(t *testing.T) {
		baseAggregate := domain.NewAggregate("test-id", "test-name")
		evt := domain.NewEvent("test.name", domain.CreateEventAggregateRef(baseAggregate))

		baseAggregate.RecordEvent(evt)
		assert.Len(t, baseAggregate.AggregateEvents(), 1)
	})

	t.Run("it should commit events", func(t *testing.T) {
		baseAggregate := domain.NewAggregate("test-id", "test-name")
		evt := domain.NewEvent("test.name", domain.CreateEventAggregateRef(baseAggregate))

		baseAggregate.RecordEvent(evt)
		require.Len(t, baseAggregate.AggregateEvents(), 1)

		baseAggregate.CommitEvents()
		require.Empty(t, baseAggregate.AggregateEvents())
		require.Equal(t, domain.AggregateVersion(1), baseAggregate.AggregateVersion())
	})

	t.Run("it should return a defensive copy of uncommitted events", func(t *testing.T) {
		baseAggregate := domain.NewAggregate("test-id", "test-name")
		evt := domain.NewEvent("test.name", domain.CreateEventAggregateRef(baseAggregate))
		baseAggregate.RecordEvent(evt)

		events := baseAggregate.AggregateEvents()
		require.Len(t, events, 1)
		events[0] = nil

		require.NotNil(t, baseAggregate.AggregateEvents()[0])
	})

	t.Run("it should return ErrNilEvent when applying a nil event", func(t *testing.T) {
		baseAggregate := domain.NewAggregate("test-id", "test-name")
		err := baseAggregate.ApplyEvent(nil)
		require.ErrorIs(t, err, domain.ErrNilEvent)
	})

	t.Run("it should apply events", func(t *testing.T) {
		baseAggregate := domain.NewAggregate("test-id", "test-name")
		evt := domain.NewEvent("test.name", domain.CreateEventAggregateRef(baseAggregate))

		handlerCalls := 0
		baseAggregate.HandleEvent("test.name", func(_ domain.Event) error {
			handlerCalls++
			return nil
		})

		require.NoError(t, baseAggregate.ApplyEvent(evt))
		assert.Equal(t, 1, handlerCalls)
	})

	t.Run("it should return the aggregate's id", func(t *testing.T) {
		base := domain.NewAggregate("test-id", "test-name")
		assert.Equal(t, "test-id", base.AggregateID())
	})

	t.Run("it should return the aggregate's name", func(t *testing.T) {
		base := domain.NewAggregate("test-id", "test-name")
		assert.Equal(t, "test-name", base.AggregateName())
	})

	t.Run("it should return the aggregate's name", func(t *testing.T) {
		base := domain.NewAggregate("test-id", "test-name")
		assert.Equal(t, "test-name", base.AggregateName())
	})

	t.Run("it should return the aggregate's version", func(t *testing.T) {
		base := domain.NewAggregate("test-id", "test-name")
		assert.Equal(t, domain.AggregateVersion(0), base.AggregateVersion())
	})

	t.Run("it should cast aggregate ID types", func(t *testing.T) {
		base := domain.NewAggregate("test-id", "test-name")
		require.NoError(t, domain.NextEvent(base, domain.NewEvent("created", domain.CreateEventAggregateRef(base))))

		casted, ok := domain.CastAggregate[string](base)
		require.True(t, ok)
		require.Equal(t, "test-id", casted.AggregateID())
		require.Len(t, casted.AggregateEvents(), 1)

		_, ok = domain.CastAggregate[int](base)
		require.False(t, ok)
	})
}
