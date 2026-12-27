package messaging_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/xfrr/go-cqrsify/messaging"
)

type InMemoryMessageBusTestSuite struct {
	suite.Suite

	sut *messaging.InMemoryMessageBus
}

func TestInMemoryMessageBusSuite(t *testing.T) {
	suite.Run(t, new(InMemoryMessageBusTestSuite))
}

func (s *InMemoryMessageBusTestSuite) SetupTest() {
	s.sut = messaging.NewInMemoryMessageBus()
}

func (s *InMemoryMessageBusTestSuite) TearDownTest() {
	err := s.sut.Close()
	s.Require().NoError(err)
}

func (s *InMemoryMessageBusTestSuite) TestNewMessageBus() {
	s.Require().NotNil(s.sut)
}

func (s *InMemoryMessageBusTestSuite) TestPublish() {
	const subject = "test.message.type.publish"
	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects(subject),
	)

	msg := messaging.NewMessage(subject)

	s.Run("should succeed when handler is subscribed", func() {
		seen := make(chan messaging.Message, 1)

		unsub, err := bus.Subscribe(
			s.T().Context(),
			messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, e messaging.Message) error {
				seen <- e
				return nil
			}),
		)
		s.Require().NoError(err)

		err = bus.Publish(s.T().Context(), msg)
		s.Require().NoError(err)

		select {
		case got := <-seen:
			s.Require().Equal(subject, got.MessageType())
		case <-s.T().Context().Done():
			s.T().Fatalf("handler was not invoked for %q", subject)
		}

		err = unsub()
		s.Require().NoError(err)
	})

	s.Run("should return error when no handler is subscribed", func() {
		otherMsg := messaging.NewMessage("other.message.type")
		err := bus.Publish(s.T().Context(), otherMsg)
		s.Require().ErrorIs(err, messaging.NoHandlersForMessageError{MessageType: otherMsg.MessageType()})
	})

	s.Run("should return error when empty message list is published", func() {
		err := bus.Publish(s.T().Context())
		s.Require().ErrorContains(err, "no messages to publish")
	})

	s.Run("should return error when handler returns error", func() {
		expectedErr := messaging.InvalidMessageTypeError{Expected: "expected", Actual: "actual"}
		unsub, err := bus.Subscribe(
			s.T().Context(),
			messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
				return expectedErr
			}),
		)
		s.Require().NoError(err)

		err = bus.Publish(s.T().Context(), msg)
		s.Require().ErrorIs(err, expectedErr)

		err = unsub()
		s.Require().NoError(err)
	})

	s.Run("should return error when publisher is closed", func() {
		err := bus.Close()
		s.Require().NoError(err)

		err = bus.Publish(s.T().Context(), msg)
		s.Require().ErrorIs(err, messaging.ErrPublishOnClosedBus)
	})
}

func (s *InMemoryMessageBusTestSuite) TestPublishRequest() {
	const subject = "test.message.type.request"
	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects(subject),
	)

	msg := messaging.NewMessage(subject)

	s.Run("should succeed when handler is subscribed", func() {
		expectedReply := messaging.NewMessage("reply.message.type")
		unsub, err := bus.SubscribeWithReply(
			s.T().Context(),
			messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.Message](func(_ context.Context, _ messaging.Message) (messaging.Message, error) {
				return expectedReply, nil
			}),
		)
		s.Require().NoError(err)

		reply, err := bus.PublishRequest(s.T().Context(), msg)
		s.Require().NoError(err)
		s.Require().Equal(expectedReply, reply)

		err = unsub()
		s.Require().NoError(err)
	})

	s.Run("should return error when no handler is subscribed", func() {
		otherMsg := messaging.NewMessage("other.message.type")
		unsub, err := bus.PublishRequest(s.T().Context(), otherMsg)
		s.Require().ErrorIs(err, messaging.NoHandlersForMessageError{MessageType: otherMsg.MessageType()})
		s.Require().Nil(unsub)
	})

	s.Run("should return error when handler returns error", func() {
		expectedErr := messaging.InvalidMessageTypeError{Expected: "expected", Actual: "actual"}
		unsub, err := bus.SubscribeWithReply(
			s.T().Context(),
			messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.Message](func(_ context.Context, _ messaging.Message) (messaging.Message, error) {
				return nil, expectedErr
			}),
		)
		s.Require().NoError(err)

		_, err = bus.PublishRequest(s.T().Context(), msg)
		s.Require().ErrorIs(err, expectedErr)

		err = unsub()
		s.Require().NoError(err)
	})
}

func (s *InMemoryMessageBusTestSuite) TestNewMessageBus_SubscribeAndPublish_Worker_Suceeds() {
	const subject = "test.message.type.3"
	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects(subject),
		messaging.ConfigureInMemoryMessageBusAsyncWorkers(2),
		messaging.ConfigureInMemoryMessageBusQueueBufferSize(2),
	)

	msg1 := messaging.NewMessage(subject)
	msg2 := messaging.NewMessage(subject)

	seen := make(chan messaging.Message, 1)

	unsub, err := bus.Subscribe(
		s.T().Context(),
		messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, e messaging.Message) error {
			seen <- e
			return nil
		}),
	)
	s.Require().NoError(err)

	err = bus.Publish(s.T().Context(), msg1, msg2)
	s.Require().NoError(err)

	for range 2 {
		select {
		case got := <-seen:
			s.Require().Equal(subject, got.MessageType())
		case <-s.T().Context().Done():
			s.T().Fatalf("handler was not invoked for %q", subject)
		}
	}

	err = unsub()
	s.Require().NoError(err)
}

func (s *InMemoryMessageBusTestSuite) TestNewMessageBus_SubscribeAndPublish_Worker_Handler_ReturnsError() {
	const subject = "test.message.type.5"

	errCh := make(chan error, 1)
	errHandler := messaging.ErrorHandlerFunc(func(msg messaging.Message, err error) {
		s.Require().Equal(subject, msg.MessageType())
		errCh <- err
	})

	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects(subject),
		messaging.ConfigureInMemoryMessageBusAsyncWorkers(1),
		messaging.ConfigureInMemoryMessageBusQueueBufferSize(1),
		messaging.ConfigureInMemoryMessageBusErrorHandler(errHandler),
	)

	msg1 := messaging.NewMessage(subject)

	expectedErr := messaging.InvalidMessageTypeError{Expected: "expected", Actual: "actual"}
	unsub, err := bus.Subscribe(
		s.T().Context(),
		messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
			return expectedErr
		}),
	)
	s.Require().NoError(err)

	err = bus.Publish(s.T().Context(), msg1)
	s.Require().NoError(err)

	select {
	case gotErr := <-errCh:
		s.Require().ErrorIs(gotErr, expectedErr)
	case <-s.T().Context().Done():
		s.T().Fatalf("error handler was not invoked for %q", subject)
	}

	err = unsub()
	s.Require().NoError(err)
}

func (s *InMemoryMessageBusTestSuite) TestAsyncPublishCloseAndUse_NoRaceOrPanic() {
	const subject = "test.message.async.race"

	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects(subject),
		messaging.ConfigureInMemoryMessageBusAsyncWorkers(4),
		messaging.ConfigureInMemoryMessageBusQueueBufferSize(16),
	)

	_, err := bus.Subscribe(
		s.T().Context(),
		messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
			return nil
		}),
	)
	s.Require().NoError(err)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			_ = bus.Publish(s.T().Context(), messaging.NewMessage(subject))
		}
	}()

	go func() {
		bus.Use(func(next messaging.MessageHandler[messaging.Message]) messaging.MessageHandler[messaging.Message] {
			return next
		})
	}()

	s.Require().NoError(bus.Close())
	<-done
}

func (s *InMemoryMessageBusTestSuite) TestAsyncWorkerUnsubscribeDuringClose_NoDeadlock() {
	const subject = "test.message.async.deadlock"

	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects(subject),
		messaging.ConfigureInMemoryMessageBusAsyncWorkers(1),
		messaging.ConfigureInMemoryMessageBusQueueBufferSize(4),
	)

	started := make(chan struct{})
	release := make(chan struct{})
	var unsub messaging.UnsubscribeFunc
	var err error

	unsub, err = bus.Subscribe(
		s.T().Context(),
		messaging.MessageHandlerFn[messaging.Message](func(_ context.Context, _ messaging.Message) error {
			close(started)
			<-release
			return unsub()
		}),
	)
	s.Require().NoError(err)

	s.Require().NoError(bus.Publish(s.T().Context(), messaging.NewMessage(subject)))
	<-started

	closed := make(chan error, 1)
	go func() {
		closed <- bus.Close()
	}()

	close(release)
	s.Require().NoError(<-closed)
}

func (s *InMemoryMessageBusTestSuite) TestSubscribeWithReply_AtomicOnDuplicate() {
	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects("subj.a", "subj.b"),
	)

	unsub, err := bus.SubscribeWithReply(
		s.T().Context(),
		messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.MessageReply](
			func(_ context.Context, msg messaging.Message) (messaging.MessageReply, error) {
				return msg, nil
			},
		),
	)
	s.Require().NoError(err)

	// Second registration must fail.
	_, err = bus.SubscribeWithReply(
		s.T().Context(),
		messaging.MessageHandlerWithReplyFn[messaging.Message, messaging.MessageReply](
			func(_ context.Context, msg messaging.Message) (messaging.MessageReply, error) {
				return msg, nil
			},
		),
	)
	s.Require().Error(err)
	s.Require().NoError(unsub())
}

func (s *InMemoryMessageBusTestSuite) TestPublishAndSubscribe_NilGuards() {
	bus := messaging.NewInMemoryMessageBus(
		messaging.ConfigureInMemoryMessageBusSubjects("subj"),
	)

	_, err := bus.Subscribe(s.T().Context(), nil)
	s.Require().Error(err)

	_, err = bus.SubscribeWithReply(s.T().Context(), nil)
	s.Require().Error(err)

	err = bus.Publish(s.T().Context(), nil)
	s.Require().Error(err)

	_, err = bus.PublishRequest(s.T().Context(), nil)
	s.Require().Error(err)
}
