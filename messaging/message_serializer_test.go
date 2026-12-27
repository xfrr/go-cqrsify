package messaging_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
)

type customWrappedMsg struct {
	messaging.BaseMessage
	Name string
}

type customPayload struct {
	Name string `json:"name,omitempty"`
}

func TestNewJSONMessage_PreservesIDForWrappedMessages(t *testing.T) {
	t.Parallel()

	msg := customWrappedMsg{
		BaseMessage: messaging.NewMessage("test.wrapped", messaging.WithID("msg-123")),
		Name:        "alice",
	}

	jm := messaging.NewJSONMessage(msg, customPayload{Name: msg.Name})
	require.Equal(t, "msg-123", jm.ID)
	require.Equal(t, "test.wrapped", jm.Type)
	require.Equal(t, "alice", jm.Payload.Name)
}

func TestJSONSerializerDeserializer_RoundTripAndEmptyPayload(t *testing.T) {
	t.Parallel()

	ser := messaging.NewJSONSerializer()
	deser := messaging.NewJSONDeserializer()

	messaging.RegisterJSONMessageSerializer(ser, "test.wrapped", func(m customWrappedMsg) messaging.JSONMessage[customPayload] {
		return messaging.NewJSONMessage(m, customPayload{Name: m.Name})
	})
	messaging.RegisterJSONMessageDeserializer(deser, "test.wrapped", func(jm messaging.JSONMessage[customPayload]) (customWrappedMsg, error) {
		return customWrappedMsg{
			BaseMessage: messaging.NewMessage(jm.Type, messaging.WithID(jm.ID)),
			Name:        jm.Payload.Name,
		}, nil
	})

	// Round-trip with payload
	orig := customWrappedMsg{
		BaseMessage: messaging.NewMessage("test.wrapped", messaging.WithID("id-1")),
		Name:        "bob",
	}
	raw, err := ser.Serialize(orig)
	require.NoError(t, err)

	decoded, err := deser.Deserialize(raw)
	require.NoError(t, err)
	got, ok := decoded.(customWrappedMsg)
	require.True(t, ok)
	require.Equal(t, "id-1", got.MessageID())
	require.Equal(t, "bob", got.Name)

	// Empty / omitted payload must not fail
	decodedEmpty, err := deser.Deserialize([]byte(`{"id":"id-2","type":"test.wrapped"}`))
	require.NoError(t, err)
	gotEmpty, ok := decodedEmpty.(customWrappedMsg)
	require.True(t, ok)
	require.Equal(t, "id-2", gotEmpty.MessageID())
	require.Empty(t, gotEmpty.Name)

	// Nil message returns error
	_, err = ser.Serialize(nil)
	require.Error(t, err)
}

func TestJSONSerializerDeserializer_ConcurrentSafety(t *testing.T) {
	t.Parallel()

	ser := messaging.NewJSONSerializer()
	deser := messaging.NewJSONDeserializer()

	messaging.RegisterJSONMessageSerializer(ser, "test.wrapped", func(m customWrappedMsg) messaging.JSONMessage[customPayload] {
		return messaging.NewJSONMessage(m, customPayload{Name: m.Name})
	})
	messaging.RegisterJSONMessageDeserializer(deser, "test.wrapped", func(jm messaging.JSONMessage[customPayload]) (customWrappedMsg, error) {
		return customWrappedMsg{
			BaseMessage: messaging.NewMessage(jm.Type, messaging.WithID(jm.ID)),
			Name:        jm.Payload.Name,
		}, nil
	})

	msg := customWrappedMsg{
		BaseMessage: messaging.NewMessage("test.wrapped", messaging.WithID("id-concurrent")),
		Name:        "carol",
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				b, err := ser.Serialize(msg)
				if !assert.NoError(t, err) {
					return
				}
				_, err = deser.Deserialize(b)
				if !assert.NoError(t, err) {
					return
				}
			}
		}()
	}
	wg.Wait()
}
