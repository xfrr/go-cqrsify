package messaging

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

const (
	// defaultQueueSize is the default size of the async delivery queue.
	defaultQueueSize = 100
	// wildcardSubject is used internally when no specific subjects are configured.
	wildcardSubject = "*"
)

var _ MessageBus = (*InMemoryMessageBus)(nil)
var _ MessageBusReplier = (*InMemoryMessageBus)(nil)

// InMemoryMessageBus is a simple, fast, process-local message bus.
type InMemoryMessageBus struct {
	opts MessageBusConfig

	mu       sync.RWMutex
	handlers map[string][]handlerEntry // subject -> handlers
	nextID   uint64                    // atomic incremental id for handlers

	// async pipeline (enabled if opts.AsyncWorkers > 0)
	queue   chan queued
	workers []worker

	// composed middleware chain applied to handlers
	mw []MessageHandlerMiddleware

	// lifecycle
	closed  bool
	closeMu sync.Mutex
	pubWg   sync.WaitGroup
	wg      sync.WaitGroup
}

type handlerEntry struct {
	id uint64
	h  MessageHandler[Message]
}

type queued struct {
	//nolint:containedctx // context is passed from publisher to worker
	ctx context.Context
	msg Message
	h   MessageHandler[Message]
}

type worker struct {
	id int
}

type replyEnvelope struct {
	MessageReply
	replyCh chan MessageReply
}

func NewInMemoryMessageBus(optFns ...MessageBusOption) *InMemoryMessageBus {
	cfg := MessageBusConfig{
		AsyncWorkers: 0,
		QueueSize:    defaultQueueSize,
		ErrorHandler: nil,
	}
	for _, fn := range optFns {
		fn(&cfg)
	}

	b := &InMemoryMessageBus{
		opts:     cfg,
		handlers: make(map[string][]handlerEntry),
	}

	if cfg.AsyncWorkers > 0 {
		qSize := max(cfg.QueueSize, 1)
		b.queue = make(chan queued, qSize)
		for i := range cfg.AsyncWorkers {
			b.addWorker(i)
		}
	}
	return b
}

func (b *InMemoryMessageBus) Publish(ctx context.Context, msgs ...Message) error {
	if err := validatePublishMessages(msgs); err != nil {
		return err
	}

	snap, err := b.snapshotHandlersAndEnter(msgs)
	if err != nil {
		return err
	}
	defer b.pubWg.Done()

	for _, msg := range msgs {
		handlers := snap[msg.MessageType()]
		if len(handlers) == 0 {
			return NoHandlersForMessageError{MessageType: msg.MessageType()}
		}
		if deliverErr := b.deliverToHandlers(ctx, msg, handlers); deliverErr != nil {
			return deliverErr
		}
	}
	return nil
}

func validatePublishMessages(msgs []Message) error {
	if len(msgs) == 0 {
		return errors.New("no messages to publish")
	}
	for _, msg := range msgs {
		if msg == nil {
			return errors.New("message cannot be nil")
		}
	}
	return nil
}

func (b *InMemoryMessageBus) snapshotHandlersAndEnter(msgs []Message) (map[string][]MessageHandler[Message], error) {
	// Snapshot handlers for the published message types under RLock and track in-flight
	// publishes via pubWg so Close() waits for all enqueues before closing b.queue.
	b.mu.RLock()
	defer b.mu.RUnlock()

	if b.closed {
		return nil, ErrPublishOnClosedBus
	}
	b.pubWg.Add(1)

	snap := make(map[string][]MessageHandler[Message], len(msgs))
	wildcardEntries := b.handlers[wildcardSubject]
	for _, msg := range msgs {
		mt := msg.MessageType()
		if _, already := snap[mt]; already {
			continue
		}
		entries := b.handlers[mt]
		total := len(entries) + len(wildcardEntries)
		if total == 0 {
			continue
		}
		cp := make([]MessageHandler[Message], 0, total)
		for i := range entries {
			cp = append(cp, entries[i].h)
		}
		for i := range wildcardEntries {
			cp = append(cp, wildcardEntries[i].h)
		}
		snap[mt] = cp
	}
	return snap, nil
}

func (b *InMemoryMessageBus) deliverToHandlers(ctx context.Context, msg Message, handlers []MessageHandler[Message]) error {
	for _, h := range handlers {
		if b.queue == nil {
			if err := b.deliverSync(ctx, h, msg); err != nil {
				return err
			}
			continue
		}
		if err := b.enqueue(ctx, h, msg); err != nil {
			return err
		}
	}
	return nil
}

func (b *InMemoryMessageBus) PublishRequest(ctx context.Context, msg Message) (Message, error) {
	if msg == nil {
		return nil, errors.New("message cannot be nil")
	}

	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return nil, ErrPublishOnClosedBus
	}
	entries := b.handlers[msg.MessageType()]
	if len(entries) == 0 {
		entries = b.handlers[wildcardSubject]
	}
	if len(entries) == 0 {
		b.mu.RUnlock()
		return nil, NoHandlersForMessageError{MessageType: msg.MessageType()}
	}
	h := entries[0].h
	b.mu.RUnlock()

	if h == nil {
		return nil, NoHandlersForMessageError{MessageType: msg.MessageType()}
	}

	wrapper, ok := h.(*inMemoryMessageBusHandlerWithReplyWrapper)
	if !ok {
		return nil, InvalidMessageTypeError{
			Expected: "inMemoryMessageBusHandlerWithReplyWrapper",
			Actual:   fmt.Sprintf("%T", h),
		}
	}

	replyCh := make(chan MessageReply, 1)
	envelopedMsg := replyEnvelope{
		MessageReply: msg,
		replyCh:      replyCh,
	}

	// Use the wrapped handler to ensure middleware is applied.
	wrappedHandler := b.wrap(wrapper)
	if err := wrappedHandler.Handle(ctx, envelopedMsg); err != nil {
		return nil, err
	}

	select {
	case reply := <-replyCh:
		return reply, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *InMemoryMessageBus) deliverSync(ctx context.Context, h MessageHandler[Message], msg Message) error {
	if err := b.wrap(h).Handle(ctx, msg); err != nil {
		if b.opts.ErrorHandler != nil {
			b.opts.ErrorHandler.Handle(msg, err)
			return nil
		}
		return err
	}
	return nil
}

func (b *InMemoryMessageBus) enqueue(ctx context.Context, h MessageHandler[Message], msg Message) error {
	select {
	case b.queue <- queued{ctx: ctx, msg: msg, h: h}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *InMemoryMessageBus) subjectsOrWildcard() []string {
	if len(b.opts.Subjects) == 0 {
		return []string{wildcardSubject}
	}
	return b.opts.Subjects
}

func (b *InMemoryMessageBus) Subscribe(_ context.Context, h MessageHandler[Message]) (UnsubscribeFunc, error) {
	if h == nil {
		return nil, errors.New("handler cannot be nil")
	}

	subjects := b.subjectsOrWildcard()
	refs := make([]subRef, 0, len(subjects))

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("cannot subscribe on closed bus")
	}
	for _, subject := range subjects {
		id := b.addHandlerLocked(subject, h)
		refs = append(refs, subRef{subject: subject, id: id})
	}
	b.mu.Unlock()

	return func() error {
		return b.unsubscribeByRefs(refs)
	}, nil
}

func (b *InMemoryMessageBus) SubscribeWithReply(_ context.Context, h MessageHandlerWithReply[Message, MessageReply]) (UnsubscribeFunc, error) {
	if h == nil {
		return nil, errors.New("handler cannot be nil")
	}

	wrapped := wrapMessageHandlerWithReply(h)
	subjects := b.subjectsOrWildcard()
	refs := make([]subRef, 0, len(subjects))

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, errors.New("cannot subscribe on closed bus")
	}
	// Pre-check all subjects before mutating b.handlers so registration is atomic.
	for _, subject := range subjects {
		if hs := b.handlers[subject]; len(hs) > 0 {
			b.mu.Unlock()
			return nil, errors.New("reply handler already exists for message type: " + subject)
		}
	}
	for _, subject := range subjects {
		id := b.addHandlerLocked(subject, wrapped)
		refs = append(refs, subRef{subject: subject, id: id})
	}
	b.mu.Unlock()

	return func() error {
		return b.unsubscribeByRefs(refs)
	}, nil
}

func (b *InMemoryMessageBus) Close() error {
	b.closeMu.Lock()
	defer b.closeMu.Unlock()

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.mu.Unlock()

	// Wait for in-flight Publish calls to finish enqueueing before closing the queue,
	// without holding b.mu so running workers can still Subscribe/Unsubscribe freely.
	b.pubWg.Wait()

	if b.queue != nil {
		close(b.queue)
	}
	b.wg.Wait()
	return nil
}

func (b *InMemoryMessageBus) Use(mw ...MessageHandlerMiddleware) {
	b.mu.Lock()
	b.mw = append(b.mw, mw...)
	b.mu.Unlock()
}

func (b *InMemoryMessageBus) addWorker(id int) {
	b.workers = append(b.workers, worker{id: id})

	b.wg.Go(func() {
		for q := range b.queue {
			h := b.wrap(q.h)
			if err := h.Handle(q.ctx, q.msg); err != nil && b.opts.ErrorHandler != nil {
				b.opts.ErrorHandler.Handle(q.msg, err)
			}
		}
	})
}

func (b *InMemoryMessageBus) wrap(h MessageHandler[Message]) MessageHandler[Message] {
	b.mu.RLock()
	mws := append([]MessageHandlerMiddleware(nil), b.mw...)
	b.mu.RUnlock()

	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// internal subscription reference
type subRef struct {
	subject string
	id      uint64
}

func (b *InMemoryMessageBus) addHandlerLocked(subject string, h MessageHandler[Message]) uint64 {
	id := atomic.AddUint64(&b.nextID, 1)
	b.handlers[subject] = append(b.handlers[subject], handlerEntry{id: id, h: h})
	return id
}

func (b *InMemoryMessageBus) unsubscribeByRefs(refs []subRef) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	for _, ref := range refs {
		hs, ok := b.handlers[ref.subject]
		if !ok || len(hs) == 0 {
			continue
		}
		for i := range hs {
			if hs[i].id == ref.id {
				last := len(hs) - 1
				if i != last {
					hs[i] = hs[last]
				}
				hs[last] = handlerEntry{}
				hs = hs[:last]
				if len(hs) == 0 {
					delete(b.handlers, ref.subject)
				} else {
					b.handlers[ref.subject] = hs
				}
				break
			}
		}
	}
	return nil
}

type inMemoryMessageBusHandlerWithReplyWrapper struct {
	h MessageHandlerWithReply[Message, MessageReply]
}

func wrapMessageHandlerWithReply(h MessageHandlerWithReply[Message, MessageReply]) MessageHandler[Message] {
	return &inMemoryMessageBusHandlerWithReplyWrapper{
		h: h,
	}
}

func (w *inMemoryMessageBusHandlerWithReplyWrapper) Handle(ctx context.Context, msg Message) error {
	env, ok := msg.(replyEnvelope)
	if !ok {
		return InvalidMessageTypeError{
			Expected: "replyEnvelope",
			Actual:   fmt.Sprintf("%T", msg),
		}
	}

	reply, err := w.h.Handle(ctx, env.MessageReply)
	if err != nil {
		return err
	}

	select {
	case env.replyCh <- reply:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
