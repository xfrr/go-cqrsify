package messaginghttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/xfrr/go-cqrsify/messaging"
	"github.com/xfrr/go-cqrsify/pkg/apix"
)

// MessageWithReplyHandler is an HTTP server for receiving messages.
type MessageWithReplyHandler struct {
	inner MessageHandler

	// messagePublisher publishes messages and waits for replies.
	messagePublisher messaging.MessagePublisherReplier

	// encoderRegistry: encoding -> encode
	encoderRegistry *MessageEncoderRegistry
}

// NewMessageWithReplyHandler creates a new MessageWithReplyHandler with the given MessagePublisher and options.
func NewMessageWithReplyHandler(msgPublisher messaging.MessagePublisherReplier, opts ...MessageHandlerWithReplyOption) *MessageWithReplyHandler {
	cfg := &MessageHandlerWithReplyOptions{
		encoderRegistry: NewMessageEncoderRegistry(),
		MessageHandlerOptions: MessageHandlerOptions{
			maxBodyBytes:    defaultMaxBodyBytes,
			decoderRegistry: NewMessageDecoderRegistry(),
		},
	}
	for _, opt := range opts {
		opt.apply(cfg)
	}

	return &MessageWithReplyHandler{
		inner: MessageHandler{
			maxBodyBytes:     cfg.maxBodyBytes,
			decoderRegistry:  cfg.decoderRegistry,
			errorMapper:      cfg.errorMapper,
			messageValidator: cfg.messageValidator,
		},
		messagePublisher: msgPublisher,
		encoderRegistry:  cfg.encoderRegistry,
	}
}

// ServeHTTP implements http.Handler.
func (h *MessageWithReplyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.messagePublisher == nil {
		apix.WriteProblem(w, apix.NewInternalServerErrorProblem("no message bus configured"))
		return
	}

	if h.inner.maxBodyBytes > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, h.inner.maxBodyBytes)
	}
	defer r.Body.Close()

	if h.inner.messageValidator != nil {
		if problem := h.inner.messageValidator.Validate(r.Context(), r); problem != nil {
			apix.WriteProblem(w, *problem)
			return
		}
	}

	msg, problem := h.decodeMessageFromHTTPRequest(r)
	if problem != nil {
		apix.WriteProblem(w, *problem)
		return
	}

	replyMsg, err := h.messagePublisher.PublishRequest(r.Context(), msg)
	if err != nil {
		h.handleError(w, err)
		return
	}

	encodedReply, err := h.encodeMessage(r.Context(), replyMsg)
	if err != nil {
		h.handleError(w, err)
		return
	}

	// TODO: Allows to use PRG (Post/Redirect/Get) pattern or similar to avoid caching issues with POST responses.
	_, _ = apix.Write(
		w,
		encodedReply.Data,
		apix.WithHeader(apix.ContentTypeHeaderKey, encodedReply.ContentType.String()),
		// Redirect to GET to avoid POST response caching issues
		apix.WithStatusCode(http.StatusOK),
	)
}

func (h *MessageWithReplyHandler) handleError(w http.ResponseWriter, err error) {
	if h.inner.errorMapper != nil {
		apix.WriteProblem(w, h.inner.errorMapper(err))
		return
	}
	apix.WriteProblem(w, apix.NewInternalServerErrorProblem("internal server error"))
}

func (h *MessageWithReplyHandler) decodeMessageFromHTTPRequest(r *http.Request) (messaging.Message, *apix.Problem) {
	return h.inner.decodeMessageFromHTTPRequest(r)
}

func (h *MessageWithReplyHandler) encodeMessage(ctx context.Context, msg messaging.Message) (*EncodedMessage, error) {
	if h.encoderRegistry == nil {
		return nil, errors.New("no message encoders configured")
	}

	encoder, err := h.encoderRegistry.Get(msg.MessageType())
	if err != nil {
		return nil, fmt.Errorf("failed to get encoder for message reply type %q: %w", msg.MessageType(), err)
	}

	encodedMsg, err := encoder.encodeFn(ctx, msg)
	if err != nil {
		return nil, fmt.Errorf("failed to encode message: %w", err)
	}

	return &EncodedMessage{
		ContentType: encodedMsg.ContentType,
		Data:        encodedMsg.Data,
	}, nil
}
