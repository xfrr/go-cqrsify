package messaginghttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/xfrr/go-cqrsify/messaging"
	"github.com/xfrr/go-cqrsify/pkg/apix"
)

// Aliases to keep external API surface familiar.
type (
	HTTPMessageRequestValidator = apix.HTTPRequestValidator
)

type HTTPMessageEncoding string

const (
	HTTPMessageEncodingJSONAPI HTTPMessageEncoding = HTTPMessageEncoding(apix.ContentTypeJSONAPI)
	HTTPMessageEncodingJSON    HTTPMessageEncoding = "application/json"
	defaultMaxBodyBytes                            = int64(1 << 20) // 1 MiB sane default
)

// MessageHandler is an HTTP server for receiving messages.
type MessageHandler struct {
	// errorMapper maps handler errors to HTTP Problems.
	errorMapper func(error) apix.Problem

	// decoderRegistry: messageType -> encoding -> decode
	decoderRegistry *MessageDecoderRegistry

	// messagePublisher is the message bus used to publish messages.
	messagePublisher messaging.MessagePublisher

	// messageValidator validates incoming HTTP requests.
	messageValidator apix.HTTPRequestValidator

	// maxBodyBytes is the maximum allowed request body size in bytes.
	// If zero or negative, no limit is applied.
	maxBodyBytes int64
}

// NewMessageHandler creates a new MessageHandler with the given MessagePublisher and options.
func NewMessageHandler(msgPublisher messaging.MessagePublisher, opts ...MessageHandlerOption) *MessageHandler {
	cfg := &MessageHandlerOptions{
		maxBodyBytes:    defaultMaxBodyBytes,
		decoderRegistry: NewMessageDecoderRegistry(),
	}
	for _, opt := range opts {
		opt.apply(cfg)
	}

	return &MessageHandler{
		messagePublisher: msgPublisher,
		maxBodyBytes:     cfg.maxBodyBytes,
		decoderRegistry:  cfg.decoderRegistry,
		errorMapper:      cfg.errorMapper,
		messageValidator: cfg.messageValidator,
	}
}

// ServeHTTP implements http.Handler.
func (handler *MessageHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if handler.messagePublisher == nil {
		apix.WriteProblem(w, apix.NewInternalServerErrorProblem("no message bus configured"))
		return
	}

	if handler.maxBodyBytes > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, handler.maxBodyBytes)
	}
	defer r.Body.Close()

	if handler.messageValidator != nil {
		if problem := handler.messageValidator.Validate(r.Context(), r); problem != nil {
			apix.WriteProblem(w, *problem)
			return
		}
	}

	msg, problem := handler.decodeMessageFromHTTPRequest(r)
	if problem != nil {
		apix.WriteProblem(w, *problem)
		return
	}

	if err := handler.messagePublisher.Publish(r.Context(), msg); err != nil {
		handler.handleDispatchError(w, err)
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

func (handler *MessageHandler) handleDispatchError(w http.ResponseWriter, err error) {
	if handler.errorMapper != nil {
		apix.WriteProblem(w, handler.errorMapper(err))
		return
	}
	apix.WriteProblem(w, apix.NewInternalServerErrorProblem("internal server error"))
}

func (handler *MessageHandler) decodeMessageFromHTTPRequest(r *http.Request) (messaging.Message, *apix.Problem) {
	if handler.decoderRegistry == nil {
		problem := apix.NewInternalServerErrorProblem("no message decoders configured")
		return nil, &problem
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get(apix.ContentTypeHeaderKey))
	if err != nil {
		problem := apix.NewUnsupportedMediaTypeProblem(fmt.Sprintf("invalid Content-Type header: %v", err))
		return nil, &problem
	}

	switch mediaType {
	case apix.ContentTypeJSONAPI.String():
		return handler.decodeWithPeeker(r, HTTPMessageEncodingJSONAPI, peekJSONAPIDocumentType)
	case string(HTTPMessageEncodingJSON):
		return handler.decodeWithPeeker(r, HTTPMessageEncodingJSON, peekJSONMessageType)
	default:
		problem := apix.NewUnsupportedMediaTypeProblem(fmt.Sprintf("unsupported content type: %s", mediaType))
		return nil, &problem
	}
}

func (handler *MessageHandler) decodeWithPeeker(
	r *http.Request,
	encoding HTTPMessageEncoding,
	peeker func([]byte) (string, error),
) (messaging.Message, *apix.Problem) {
	// Read entire (bounded) body so we can unmarshal multiple times.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			problem := apix.NewProblem(
				http.StatusRequestEntityTooLarge,
				http.StatusText(http.StatusRequestEntityTooLarge),
				"request body too large",
			)
			return nil, &problem
		}
		problem := apix.NewBadRequestProblem(fmt.Sprintf("failed to read request body: %s", err))
		return nil, &problem
	}

	// Restore body for downstream decoder
	r.Body = io.NopCloser(bytes.NewReader(body))

	msgType, peekErr := peeker(body)
	if peekErr != nil {
		problem := apix.NewBadRequestProblem(peekErr.Error())
		return nil, &problem
	}

	decoder, err := handler.decoderRegistry.Get(msgType, encoding)
	if err != nil {
		switch {
		case errors.Is(err, ErrMessageDecoderNotFoundForType):
			problem := apix.NewNotFoundProblem(fmt.Sprintf("no decoder registered for message type: %s", msgType))
			return nil, &problem
		case errors.Is(err, ErrMessageDecoderNotFoundForEncoding):
			problem := apix.NewUnsupportedMediaTypeProblem(fmt.Sprintf("no decoder registered for message type %q and encoding %q", msgType, encoding))
			return nil, &problem
		default:
			problem := apix.NewInternalServerErrorProblem(fmt.Sprintf("failed to get decoder for message type %q and encoding %q: %v", msgType, encoding, err))
			return nil, &problem
		}
	}

	// Ensure the decoder sees the same body
	r.Body = io.NopCloser(bytes.NewReader(body))

	msg, err := decoder(r)
	if err != nil {
		problem := apix.NewBadRequestProblem(fmt.Sprintf("failed to decode message %q: %v", msgType, err))
		return nil, &problem
	}
	return msg, nil
}

func peekJSONMessageType(body []byte) (string, error) {
	var env struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return "", fmt.Errorf("failed to unmarshal JSON message: %w", err)
	}
	if env.Type == "" {
		return "", errors.New("missing type in JSON message")
	}
	return env.Type, nil
}

func peekJSONAPIDocumentType(body []byte) (string, error) {
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return "", fmt.Errorf("failed to unmarshal JSON:API document: %w", err)
	}

	raw := bytes.TrimSpace(env.Data)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", errors.New("missing type in JSON:API document data")
	}

	if raw[0] == '[' {
		var items []struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &items); err != nil {
			return "", fmt.Errorf("failed to unmarshal JSON:API document: %w", err)
		}
		if len(items) == 0 || items[0].Type == "" {
			return "", errors.New("missing type in JSON:API document data")
		}
		return items[0].Type, nil
	}

	var item struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		return "", fmt.Errorf("failed to unmarshal JSON:API document: %w", err)
	}
	if item.Type == "" {
		return "", errors.New("missing type in JSON:API document data")
	}
	return item.Type, nil
}

func makeMessageDecoder[P any](decodeFunc func(context.Context, apix.SingleDocument[P]) (messaging.Message, error)) func(*http.Request) (messaging.Message, error) {
	return func(r *http.Request) (messaging.Message, error) {
		defer r.Body.Close()

		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}

		doc, err := apix.UnmarshalSingleDocument[P](bodyBytes)
		if err != nil {
			return nil, err
		}

		return decodeFunc(r.Context(), doc)
	}
}

// RegisterJSONSingleDocumentMessageDecoder registers a JSON:API message decoder for the given message type.
// If a decoder for the same message type and encoding already exists, an error is returned.
func RegisterJSONSingleDocumentMessageDecoder[A any](handler *MessageHandler, msgType string, decodeFunc func(context.Context, apix.SingleDocument[A]) (messaging.Message, error)) error {
	return handler.decoderRegistry.Register(
		msgType,
		HTTPMessageEncodingJSONAPI,
		makeMessageDecoder(decodeFunc),
	)
}

// RegisterJSONMessageDecoder registers a plain application/json decoder for the given message type.
// If a decoder for the same message type and encoding already exists, an error is returned.
func RegisterJSONMessageDecoder[P any](
	handler *MessageHandler,
	msgType string,
	decodeFunc func(context.Context, messaging.JSONMessage[P]) (messaging.Message, error),
) error {
	return handler.decoderRegistry.Register(
		msgType,
		HTTPMessageEncodingJSON,
		func(r *http.Request) (messaging.Message, error) {
			defer r.Body.Close()

			bodyBytes, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}

			var msg messaging.JSONMessage[P]
			if unmarshalErr := json.Unmarshal(bodyBytes, &msg); unmarshalErr != nil {
				return nil, unmarshalErr
			}

			return decodeFunc(r.Context(), msg)
		},
	)
}

// RegisterJSONManyDocumentMessageDecoder registers a JSON:API message decoder for the given message type that decodes ManyDocument.
// If a decoder for the same message type and encoding already exists, an error is returned.
func RegisterJSONManyDocumentMessageDecoder[A any](
	handler *MessageHandler,
	msgType string,
	decodeFunc func(context.Context, apix.ManyDocument[A]) (messaging.Message, error),
) error {
	return handler.decoderRegistry.Register(
		msgType,
		HTTPMessageEncodingJSONAPI,
		func(r *http.Request) (messaging.Message, error) {
			defer r.Body.Close()

			bodyBytes, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}

			doc, err := apix.UnmarshalManyDocument[A](bodyBytes)
			if err != nil {
				return nil, err
			}

			return decodeFunc(r.Context(), doc)
		},
	)
}
