package messagingnats

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	cqrsifyerrors "github.com/xfrr/go-cqrsify/errors"
	"github.com/xfrr/go-cqrsify/messaging"
)

type fakeJSMsg struct {
	jetstream.Msg
	data       []byte
	headers    nats.Header
	acked      atomic.Bool
	naked      atomic.Bool
	termed     atomic.Bool
	termReason string
}

func (m *fakeJSMsg) Data() []byte         { return m.data }
func (m *fakeJSMsg) Headers() nats.Header { return m.headers }
func (m *fakeJSMsg) Ack() error           { m.acked.Store(true); return nil }
func (m *fakeJSMsg) Nak() error           { m.naked.Store(true); return nil }
func (m *fakeJSMsg) TermWithReason(reason string) error {
	m.termed.Store(true)
	m.termReason = reason
	return nil
}

type fakeConsumeContext struct {
	jetstream.ConsumeContext
	closed  chan struct{}
	drained atomic.Bool
}

func newFakeConsumeContext() *fakeConsumeContext {
	return &fakeConsumeContext{closed: make(chan struct{})}
}

func (c *fakeConsumeContext) Drain() {
	if c.drained.CompareAndSwap(false, true) {
		close(c.closed)
	}
}

func (c *fakeConsumeContext) Closed() <-chan struct{} {
	return c.closed
}

type fakeConsumer struct {
	jetstream.Consumer
	nextMsg  jetstream.Msg
	nextErr  error
	nextWait chan struct{}
	handler  jetstream.MessageHandler
	cc       *fakeConsumeContext
}

func (c *fakeConsumer) Next(_ ...jetstream.FetchOpt) (jetstream.Msg, error) {
	if c.nextWait != nil {
		<-c.nextWait
	}
	return c.nextMsg, c.nextErr
}

func (c *fakeConsumer) Consume(handler jetstream.MessageHandler, _ ...jetstream.PullConsumeOpt) (jetstream.ConsumeContext, error) {
	c.handler = handler
	if c.cc == nil {
		c.cc = newFakeConsumeContext()
	}
	return c.cc, nil
}

type fakeJetStream struct {
	jetstream.JetStream
	mu               sync.Mutex
	published        []*nats.Msg
	createdConsumers []jetstream.ConsumerConfig
	deletedConsumers []string
	replyConsumer    *fakeConsumer
	seq              uint64
}

func (f *fakeJetStream) PublishMsg(_ context.Context, msg *nats.Msg, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	f.published = append(f.published, msg)
	return &jetstream.PubAck{Stream: "test", Sequence: f.seq}, nil
}

func (f *fakeJetStream) CreateConsumer(_ context.Context, _ string, cfg jetstream.ConsumerConfig) (jetstream.Consumer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createdConsumers = append(f.createdConsumers, cfg)
	return f.replyConsumer, nil
}

func (f *fakeJetStream) DeleteConsumer(_ context.Context, _ string, consumer string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletedConsumers = append(f.deletedConsumers, consumer)
	return nil
}

func TestJetStreamPublisher_PublishAndPublishRequest(t *testing.T) {
	t.Parallel()

	replyBytes, err := messaging.DefaultJSONSerializer.Serialize(messaging.NewMessage("order.get.reply", messaging.WithID("r-1")))
	if err != nil {
		t.Fatalf("serialize reply: %v", err)
	}
	replyMsg := &fakeJSMsg{data: replyBytes, headers: nats.Header{}}
	js := &fakeJetStream{replyConsumer: &fakeConsumer{nextMsg: replyMsg}}

	pub, err := NewJetStreamMessagePublisher(js, "orders", WithJetStreamPublishMaxReplyWait(time.Second))
	if err != nil {
		t.Fatalf("NewJetStreamMessagePublisher: %v", err)
	}

	// Publish
	if pubErr := pub.Publish(t.Context(), messaging.NewMessage("order.created", messaging.WithID("m-1"))); pubErr != nil {
		t.Fatalf("Publish: %v", pubErr)
	}
	if len(js.published) != 1 || js.published[0].Subject != "order.created" {
		t.Fatalf("unexpected published messages: %+v", js.published)
	}

	// PublishRequest success -> receives reply, acks it, and deletes temporary consumer
	got, err := pub.PublishRequest(t.Context(), messaging.NewMessage("order.get", messaging.WithID("q-1")))
	if err != nil {
		t.Fatalf("PublishRequest: %v", err)
	}
	if got.MessageType() != "order.get.reply" || got.MessageID() != "r-1" {
		t.Fatalf("unexpected reply: %+v", got)
	}
	if !replyMsg.acked.Load() {
		t.Fatal("expected reply message to be acked")
	}
	if len(js.deletedConsumers) != 1 {
		t.Fatalf("expected temporary reply consumer to be deleted, got %v", js.deletedConsumers)
	}
	if js.createdConsumers[0].InactiveThreshold <= 0 {
		t.Fatal("expected InactiveThreshold > 0 on temporary reply consumer")
	}
}

func TestJetStreamPublisher_PublishRequest_PropagatesRemoteErrorAndCtxCancel(t *testing.T) {
	t.Parallel()

	// 1) Remote error header
	errReply := &fakeJSMsg{
		headers: nats.Header{replyErrorHeaderKey: []string{"order not found"}},
	}
	js := &fakeJetStream{replyConsumer: &fakeConsumer{nextMsg: errReply}}
	pub, err := NewJetStreamMessagePublisher(js, "orders")
	if err != nil {
		t.Fatalf("NewJetStreamMessagePublisher: %v", err)
	}

	_, err = pub.PublishRequest(t.Context(), messaging.NewMessage("order.get", messaging.WithID("q-2")))
	if err == nil || err.Error() != "remote handler error: order not found" {
		t.Fatalf("expected remote handler error, got %v", err)
	}
	if !errReply.acked.Load() {
		t.Fatal("expected error reply to be acked")
	}
	if len(js.deletedConsumers) != 1 {
		t.Fatal("expected temporary consumer to be deleted on remote error")
	}

	// 2) Context cancellation unblocks promptly and deletes temporary consumer
	block := make(chan struct{})
	defer close(block)
	jsCancel := &fakeJetStream{replyConsumer: &fakeConsumer{nextWait: block}}
	pubCancel, err := NewJetStreamMessagePublisher(jsCancel, "orders", WithJetStreamPublishMaxReplyWait(5*time.Second))
	if err != nil {
		t.Fatalf("NewJetStreamMessagePublisher: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, err = pubCancel.PublishRequest(ctx, messaging.NewMessage("order.get", messaging.WithID("q-3")))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
	if len(jsCancel.deletedConsumers) != 1 {
		t.Fatal("expected temporary consumer to be deleted on context cancel")
	}
}

func TestJetStreamConsumer_Subscribe_AckNakTermAndUnsubscribe(t *testing.T) {
	t.Parallel()

	fc := &fakeConsumer{}
	js := &fakeJetStream{}
	cfg := NewJetStreamMessageConsumerConfig(
		WithJetStreamConsumerErrorHandler[jetstream.ConsumerConfig](messaging.ErrorHandlerFunc(func(_ messaging.Message, _ error) {})),
	)
	cons := newConsumer(js, fc, "orders", cfg)

	var handlerErr error
	unsub, err := cons.Subscribe(t.Context(), messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
		return handlerErr
	}))
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	validData, _ := messaging.DefaultJSONSerializer.Serialize(messaging.NewMessage("order.created", messaging.WithID("1")))

	// Success -> Ack
	handlerErr = nil
	mOK := &fakeJSMsg{data: validData, headers: nats.Header{}}
	fc.handler(mOK)
	if !mOK.acked.Load() {
		t.Fatal("expected Ack on success")
	}

	// Permanent error -> Term
	handlerErr = cqrsifyerrors.NewPermanentError(errors.New("invalid"))
	mPerm := &fakeJSMsg{data: validData, headers: nats.Header{}}
	fc.handler(mPerm)
	if !mPerm.termed.Load() || mPerm.naked.Load() {
		t.Fatal("expected Term on permanent error")
	}

	// Retryable error -> Nak
	handlerErr = cqrsifyerrors.NewRetryableError(errors.New("temporary"))
	mRetry := &fakeJSMsg{data: validData, headers: nats.Header{}}
	fc.handler(mRetry)
	if !mRetry.naked.Load() || mRetry.termed.Load() {
		t.Fatal("expected Nak on retryable error")
	}

	// Unsubscribe drains and waits for Closed()
	if unsubErr := unsub(); unsubErr != nil {
		t.Fatalf("unsub: %v", unsubErr)
	}
	if !fc.cc.drained.Load() {
		t.Fatal("expected Drain to be called on unsubscribe")
	}
}

func TestJetStreamConsumer_SubscribeWithReply_SuccessErrorAndRetryable(t *testing.T) {
	t.Parallel()

	fc := &fakeConsumer{}
	js := &fakeJetStream{}
	cfg := NewJetStreamMessageConsumerConfig(
		WithJetStreamConsumerErrorHandler[jetstream.ConsumerConfig](messaging.ErrorHandlerFunc(func(_ messaging.Message, _ error) {})),
	)
	cons := newConsumer(js, fc, "orders", cfg)

	var replyToReturn messaging.MessageReply
	var errToReturn error
	_, err := cons.SubscribeWithReply(t.Context(), messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.MessageReply](
		func(_ context.Context, _ messaging.Message) (messaging.MessageReply, error) {
			return replyToReturn, errToReturn
		},
	))
	if err != nil {
		t.Fatalf("SubscribeWithReply: %v", err)
	}

	reqData, _ := messaging.DefaultJSONSerializer.Serialize(messaging.NewMessage("order.get", messaging.WithID("1")))

	// 1) Success -> publishes reply & acks
	replyToReturn = messaging.NewMessage("order.get.reply", messaging.WithID("r-1"))
	errToReturn = nil
	m1 := &fakeJSMsg{data: reqData, headers: nats.Header{replyHeaderKey: []string{"order.get.reply.1"}}}
	fc.handler(m1)
	if !m1.acked.Load() || len(js.published) != 1 || js.published[0].Subject != "order.get.reply.1" {
		t.Fatalf("expected ack + reply publish, published=%d", len(js.published))
	}

	// 2) Permanent/non-retryable error -> sends error reply header & terms
	replyToReturn = nil
	errToReturn = errors.New("not found")
	m2 := &fakeJSMsg{data: reqData, headers: nats.Header{replyHeaderKey: []string{"order.get.reply.2"}}}
	fc.handler(m2)
	if !m2.termed.Load() || len(js.published) != 2 || js.published[1].Header.Get(replyErrorHeaderKey) != "not found" {
		t.Fatalf("expected term + error reply header, published=%+v", js.published)
	}

	// 3) Retryable error -> Naks without sending premature error reply
	errToReturn = cqrsifyerrors.NewRetryableError(errors.New("db busy"))
	m3 := &fakeJSMsg{data: reqData, headers: nats.Header{replyHeaderKey: []string{"order.get.reply.3"}}}
	fc.handler(m3)
	if !m3.naked.Load() || len(js.published) != 2 {
		t.Fatalf("expected Nak without publishing error reply, published=%d", len(js.published))
	}
}

func TestSubjectBuildersAndConsumerName(t *testing.T) {
	t.Parallel()

	sb := NewMessageTypeSubjectBuilder()
	if got := sb.Build(messaging.NewMessage("user.created")); got != "user.created" {
		t.Fatalf("SubjectBuilder = %q, want user.created", got)
	}

	rsb := NewMessageTypeReplySubjectBuilder()
	if got := rsb.Build(messaging.NewMessage("user.get", messaging.WithID("abc"))); got != "user.get.reply.abc" {
		t.Fatalf("ReplySubjectBuilder(ID) = %q, want user.get.reply.abc", got)
	}
	if got := rsb.Build(messaging.NewMessage("user.get")); got == "" {
		t.Fatal("expected non-empty reply subject fallback")
	}

	if got := consumerNameFromMessageType("com.acme.order.created.v1"); got != "com_acme_order_created_v1" {
		t.Fatalf("consumerNameFromMessageType = %q", got)
	}
}
