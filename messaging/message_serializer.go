package messaging

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

var _ MessageSerializer = (*JSONSerializer)(nil)
var _ MessageDeserializer = (*JSONDeserializer)(nil)

type JSONMessage[P any] struct {
	ID        string            `json:"id,omitempty"`
	Type      string            `json:"type"`
	Source    string            `json:"source,omitempty"`
	SchemaURI string            `json:"schemaUri,omitempty"`
	Payload   P                 `json:"payload,omitempty"`
	Timestamp time.Time         `json:"timestamp"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// MessageSerializer defines a function type for serializing messages into byte slices.
type MessageSerializer interface {
	Serialize(msg Message) ([]byte, error)
}

// MessageDeserializer defines a function type for deserializing byte slices into messages.
type MessageDeserializer interface {
	Deserialize(msgData []byte) (Message, error)
}

type JSONMessageEncoder[T Message, P any] func(msg T) JSONMessage[P]
type JSONMessageDecoder[T Message, P any] func(jsonMessage JSONMessage[P]) (T, error)

// DefaultJSONSerializer is the default JSON-based message serializer.
var DefaultJSONSerializer = defaultJSONSerializer{}
var DefaultJSONDeserializer = defaultJSONDeserializer{}

// defaultJSONSerializer is the default implementation of MessageSerializer.
// It serializes messages into JSON format without payload.
type defaultJSONSerializer struct{}

// Serialize implements MessageSerializer.
func (s defaultJSONSerializer) Serialize(msg Message) ([]byte, error) {
	jsonMessage := JSONMessage[any]{
		ID:        msg.MessageID(),
		Type:      msg.MessageType(),
		Source:    msg.MessageSource(),
		SchemaURI: msg.MessageSchemaURI(),
		Timestamp: msg.MessageTimestamp(),
		Metadata:  msg.MessageMetadata(),
	}

	return json.Marshal(jsonMessage)
}

type defaultJSONDeserializer struct{}

// Deserialize implements MessageDeserializer.
// It deserializes messages from JSON format without payload.
func (s defaultJSONDeserializer) Deserialize(msgData []byte) (Message, error) {
	jsonMessage := JSONMessage[any]{}
	if err := json.Unmarshal(msgData, &jsonMessage); err != nil {
		return nil, err
	}

	baseMsg := BaseMessage{
		id:        jsonMessage.ID,
		_type:     jsonMessage.Type,
		schema:    jsonMessage.SchemaURI,
		source:    jsonMessage.Source,
		timestamp: jsonMessage.Timestamp,
		metadata:  jsonMessage.Metadata,
	}

	return baseMsg, nil
}

// JSONSerializer is a thread-safe JSON-based serializer.
type JSONSerializer struct {
	mu       sync.RWMutex
	encoders map[string]func(msg Message) ([]byte, error)
}

// NewJSONSerializer creates a new JSONSerializer with the given serializers.
func NewJSONSerializer() *JSONSerializer {
	return &JSONSerializer{
		encoders: make(map[string]func(msg Message) ([]byte, error)),
	}
}

// RegisterEncoder registers a serializer function for the given message type.
func (s *JSONSerializer) RegisterEncoder(msgType string, encoder func(msg Message) ([]byte, error)) {
	s.mu.Lock()
	if s.encoders == nil {
		s.encoders = make(map[string]func(msg Message) ([]byte, error))
	}
	s.encoders[msgType] = encoder
	s.mu.Unlock()
}

// Serialize implements MessageSerializer.
func (s *JSONSerializer) Serialize(msg Message) ([]byte, error) {
	if msg == nil {
		return nil, errors.New("message cannot be nil")
	}

	s.mu.RLock()
	encoder, ok := s.encoders[msg.MessageType()]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("no encoder registered for message type %s", msg.MessageType())
	}
	return encoder(msg)
}

// JSONDeserializer holds JSON decoders for different message types.
type JSONDeserializer struct {
	mu               sync.RWMutex
	decoders         map[string]func([]byte) (Message, error)
	envelopeDecoders map[string]func(JSONMessage[json.RawMessage]) (Message, error)
}

// NewJSONDeserializer creates a new JSONDeserializer with the given deserializers.
func NewJSONDeserializer() *JSONDeserializer {
	return &JSONDeserializer{
		decoders:         make(map[string]func([]byte) (Message, error)),
		envelopeDecoders: make(map[string]func(JSONMessage[json.RawMessage]) (Message, error)),
	}
}

// RegisterDecoder registers a deserializer function for the given message type.
func (d *JSONDeserializer) RegisterDecoder(msgType string, decoder func([]byte) (Message, error)) {
	d.mu.Lock()
	if d.decoders == nil {
		d.decoders = make(map[string]func([]byte) (Message, error))
	}
	d.decoders[msgType] = decoder
	delete(d.envelopeDecoders, msgType)
	d.mu.Unlock()
}

func (d *JSONDeserializer) registerEnvelopeDecoder(msgType string, decoder func(JSONMessage[json.RawMessage]) (Message, error)) {
	d.mu.Lock()
	if d.envelopeDecoders == nil {
		d.envelopeDecoders = make(map[string]func(JSONMessage[json.RawMessage]) (Message, error))
	}
	d.envelopeDecoders[msgType] = decoder
	delete(d.decoders, msgType)
	d.mu.Unlock()
}

// Deserialize implements MessageDeserializer.
func (d *JSONDeserializer) Deserialize(msgData []byte) (Message, error) {
	var jsonMessage JSONMessage[json.RawMessage]
	if err := json.Unmarshal(msgData, &jsonMessage); err != nil {
		return nil, err
	}

	d.mu.RLock()
	envDecoder, hasEnv := d.envelopeDecoders[jsonMessage.Type]
	rawDecoder, hasRaw := d.decoders[jsonMessage.Type]
	d.mu.RUnlock()

	if hasEnv {
		return envDecoder(jsonMessage)
	}
	if hasRaw {
		return rawDecoder(msgData)
	}
	return nil, fmt.Errorf("no decoder registered for message type %s", jsonMessage.Type)
}

// RegisterJSONMessageSerializer is a helper function to register a payload serializer for a specific message type.
func RegisterJSONMessageSerializer[T Message, P any](s *JSONSerializer, msgType string, encoder JSONMessageEncoder[T, P]) *JSONSerializer {
	s.RegisterEncoder(msgType, func(msg Message) ([]byte, error) {
		castMsg, ok := msg.(T)
		if !ok {
			return nil, InvalidMessageTypeError{
				Actual:   fmt.Sprintf("%T", msg),
				Expected: fmt.Sprintf("%T", castMsg),
			}
		}

		jsonMessage := encoder(castMsg)
		return json.Marshal(jsonMessage)
	})
	return s
}

// RegisterJSONMessageDeserializer is a helper function to register a payload deserializer for a specific message type.
func RegisterJSONMessageDeserializer[T Message, P any](d *JSONDeserializer, msgType string, decoder JSONMessageDecoder[T, P]) *JSONDeserializer {
	d.registerEnvelopeDecoder(msgType, func(jsonMessage JSONMessage[json.RawMessage]) (Message, error) {
		var payload P
		trimmed := bytes.TrimSpace(jsonMessage.Payload)
		if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
			if err := json.Unmarshal(trimmed, &payload); err != nil {
				return nil, err
			}
		}

		typedMessage := JSONMessage[P]{
			ID:        jsonMessage.ID,
			Type:      jsonMessage.Type,
			Source:    jsonMessage.Source,
			SchemaURI: jsonMessage.SchemaURI,
			Payload:   payload,
			Timestamp: jsonMessage.Timestamp,
			Metadata:  jsonMessage.Metadata,
		}

		return decoder(typedMessage)
	})
	return d
}

func NewJSONMessage[P any](msg Message, payload P) JSONMessage[P] {
	return JSONMessage[P]{
		ID:        msg.MessageID(),
		Type:      msg.MessageType(),
		Source:    msg.MessageSource(),
		SchemaURI: msg.MessageSchemaURI(),
		Payload:   payload,
		Timestamp: msg.MessageTimestamp(),
		Metadata:  msg.MessageMetadata(),
	}
}
