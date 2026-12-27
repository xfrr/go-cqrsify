package messagingnats_test

import (
	"context"
	"errors"
	"testing"

	"github.com/xfrr/go-cqrsify/messaging"
	messagingnats "github.com/xfrr/go-cqrsify/messaging/nats"
)

type failingSerializer struct {
	err error
}

func (f failingSerializer) Serialize(_ messaging.Message) ([]byte, error) {
	return nil, f.err
}

func TestNewJetStreamMessagePublisher_ValidatesInputs(t *testing.T) {
	t.Parallel()

	if _, err := messagingnats.NewJetStreamMessagePublisher(nil, "stream"); err == nil {
		t.Fatal("expected error for nil JetStream")
	}
}

func TestNewPubSubMessagePublisher_ValidatesNilConn(t *testing.T) {
	t.Parallel()

	if _, err := messagingnats.NewPubSubMessagePublisher(nil); err == nil {
		t.Fatal("expected error for nil nats.Conn")
	}
}

func TestDefaultConfigs_HaveNonNilOTELPropagator(t *testing.T) {
	t.Parallel()

	jsPubCfg := messagingnats.NewJetStreamMessagePublisherConfig()
	if jsPubCfg.OTELPropagator == nil {
		t.Fatal("expected non-nil default OTELPropagator for JetStream publisher")
	}

	jsConsCfg := messagingnats.NewJetStreamMessageConsumerConfig()
	if jsConsCfg.OTELPropagator == nil {
		t.Fatal("expected non-nil default OTELPropagator for JetStream consumer")
	}

	psPubCfg := messagingnats.NewPubSubMessagePublisherConfig()
	if psPubCfg.OTELPropagator == nil {
		t.Fatal("expected non-nil default OTELPropagator for PubSub publisher")
	}

	psConsCfg := messagingnats.NewPubSubMessageConsumerConfig()
	if psConsCfg.OTELPropagator == nil {
		t.Fatal("expected non-nil default OTELPropagator for PubSub consumer")
	}
}

func TestPubSubPublisherConfig_FailingSerializer(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("boom")
	cfg := messagingnats.NewPubSubMessagePublisherConfig(
		messagingnats.WithPubSubPublisherSerializer(failingSerializer{err: wantErr}),
		messagingnats.WithPubSubPublisherErrorHandler(nil),
	)
	if _, err := cfg.Serializer.Serialize(messaging.NewMessage("test")); !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	_ = context.Background()
}
