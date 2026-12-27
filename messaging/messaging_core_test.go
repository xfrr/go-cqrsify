package messaging_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
)

type testCmd struct {
	messaging.BaseCommand
	Value string
}

type testEvt struct {
	messaging.BaseEvent
	Detail string
}

type testQry struct {
	messaging.BaseQuery
	Filter string
}

type testReply struct {
	messaging.BaseQueryReply
	Result string
}

func TestMessageOptionsAndFromJSONHelpers(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	base := messaging.NewMessage("order.created",
		messaging.WithID("id-1"),
		messaging.WithSchema("https://example.com/schema"),
		messaging.WithSource("orders-svc"),
		messaging.WithTimestamp(ts),
		messaging.WithMetadata(map[string]string{"k1": "v1"}),
		messaging.WithMetadataKeyValue("k2", "v2"),
	)

	require.Equal(t, "id-1", base.MessageID())
	require.Equal(t, "order.created", base.MessageType())
	require.Equal(t, "https://example.com/schema", base.MessageSchemaURI())
	require.Equal(t, "orders-svc", base.MessageSource())
	require.Equal(t, ts, base.MessageTimestamp())
	require.Equal(t, map[string]string{"k1": "v1", "k2": "v2"}, base.MessageMetadata())

	raw, err := messaging.DefaultJSONSerializer.Serialize(base)
	require.NoError(t, err)

	decoded, err := messaging.DefaultJSONDeserializer.Deserialize(raw)
	require.NoError(t, err)
	require.Equal(t, base.MessageID(), decoded.MessageID())
	require.Equal(t, base.MessageType(), decoded.MessageType())
	require.Equal(t, base.MessageSource(), decoded.MessageSource())

	jm := messaging.NewJSONMessage(base, map[string]string{"a": "b"})
	cmd := messaging.NewCommandFromJSON(jm)
	require.Equal(t, "id-1", cmd.CommandID())

	evt := messaging.NewEventFromJSON(jm)
	require.Equal(t, "id-1", evt.EventID())

	qry := messaging.NewQueryFromJSON(jm)
	require.Equal(t, "id-1", qry.QueryID())

	qryWithOpt := messaging.NewBaseQuery("q.get", messaging.WithQueryID("q-99"))
	require.Equal(t, "q-99", qryWithOpt.QueryID())

	qReply := messaging.NewBaseQueryReply(qryWithOpt, messaging.WithID("r-99"))
	require.Equal(t, "q.get.reply", qReply.MessageType())
	require.Equal(t, "r-99", qReply.MessageID())

	qReplyFromJSON := messaging.NewQueryReplyFromJSON(jm)
	require.Equal(t, "id-1", qReplyFromJSON.MessageID())
}

func TestRoutersAndSubscribeHelpers(t *testing.T) {
	t.Parallel()

	// Command router + RegisterCommandHandlerTypedRouter
	cmdRouter := messaging.NewCommandHandlerTypedRouter()
	var gotCmd string
	messaging.RegisterCommandHandlerTypedRouter(&cmdRouter.MessageHandlerTypedRouter, "cmd.a",
		messaging.MessageHandlerFn[testCmd](func(_ context.Context, c testCmd) error {
			gotCmd = c.Value
			return nil
		}),
	)
	require.NoError(t, cmdRouter.Handle(t.Context(), testCmd{BaseCommand: messaging.NewBaseCommand("cmd.a"), Value: "ok"}))
	require.Equal(t, "ok", gotCmd)

	// Command router with reply
	cmdReplyRouter := messaging.NewCommandHandlerWithReplyTypedRouter()
	require.NoError(t, cmdReplyRouter.Register("cmd.r",
		messaging.CommandHandlerWithReplyFn(func(_ context.Context, c testCmd) (testReply, error) {
			return testReply{Result: "replied:" + c.Value}, nil
		}),
	))
	rep, err := cmdReplyRouter.Handle(t.Context(), testCmd{BaseCommand: messaging.NewBaseCommand("cmd.r"), Value: "hi"})
	require.NoError(t, err)
	require.Equal(t, "replied:hi", rep.(testReply).Result)

	// Event router + RegisterEventHandlerTypedRouter
	evtRouter := messaging.NewEventHandlerTypedRouter()
	var gotEvt string
	messaging.RegisterEventHandlerTypedRouter(evtRouter, "evt.a",
		messaging.MessageHandlerFn[testEvt](func(_ context.Context, e testEvt) error {
			gotEvt = e.Detail
			return nil
		}),
	)
	require.NoError(t, evtRouter.Handle(t.Context(), testEvt{BaseEvent: messaging.NewBaseEvent("evt.a"), Detail: "happened"}))
	require.Equal(t, "happened", gotEvt)
	// Unregistered event returns nil
	require.NoError(t, evtRouter.Handle(t.Context(), testEvt{BaseEvent: messaging.NewBaseEvent("evt.unknown")}))

	// Subscribe helpers + DispatchCommand + Event/Command/Query buses
	cmdBus := messaging.NewInMemoryCommandBus(messaging.ConfigureInMemoryMessageBusSubjects("cmd.h"))
	cmdBus.Use(messaging.TimeoutMiddleware(time.Second))
	unsubCmd, err := messaging.RegisterCommandHandler(t.Context(), cmdBus,
		messaging.MessageHandlerFn[testCmd](func(_ context.Context, c testCmd) error {
			gotCmd = c.Value
			return nil
		}),
	)
	require.NoError(t, err)
	require.NoError(t, messaging.DispatchCommand(t.Context(), cmdBus, testCmd{BaseCommand: messaging.NewBaseCommand("cmd.h"), Value: "dispatched"}))
	require.Equal(t, "dispatched", gotCmd)
	require.NoError(t, unsubCmd())
	require.NoError(t, cmdBus.Close())

	evtBus := messaging.NewInMemoryEventBus(messaging.ConfigureInMemoryMessageBusSubjects("evt.h"))
	evtBus.Use(messaging.TimeoutMiddleware(time.Second))
	unsubEvt, err := messaging.SubscribeEvent(t.Context(), evtBus,
		messaging.MessageHandlerFn[testEvt](func(_ context.Context, e testEvt) error {
			gotEvt = e.Detail
			return nil
		}),
	)
	require.NoError(t, err)
	require.NoError(t, evtBus.Publish(t.Context(), testEvt{BaseEvent: messaging.NewBaseEvent("evt.h"), Detail: "subscribed"}))
	require.Equal(t, "subscribed", gotEvt)
	require.NoError(t, unsubEvt())
	require.NoError(t, evtBus.Close())

	msgBus := messaging.NewInMemoryMessageBus(messaging.ConfigureInMemoryMessageBusSubjects("msg.h"))
	unsubMsg, err := messaging.RegisterMessageHandler(t.Context(), msgBus,
		messaging.MessageHandlerFn[testCmd](func(_ context.Context, c testCmd) error {
			gotCmd = c.Value
			return nil
		}),
	)
	require.NoError(t, err)
	require.NoError(t, msgBus.Publish(t.Context(), testCmd{BaseCommand: messaging.NewBaseCommand("msg.h"), Value: "msg"}))
	require.Equal(t, "msg", gotCmd)
	require.NoError(t, unsubMsg())

	unsubMsgRep, err := messaging.RegisterMessageHandlerWithReply(t.Context(), msgBus,
		messaging.MessageHandlerWithReplyFn[testQry, testReply](func(_ context.Context, q testQry) (testReply, error) {
			return testReply{Result: q.Filter}, nil
		}),
	)
	require.NoError(t, err)
	rMsg, err := msgBus.PublishRequest(t.Context(), testQry{BaseQuery: messaging.NewBaseQuery("msg.h"), Filter: "active"})
	require.NoError(t, err)
	require.Equal(t, "active", rMsg.(testReply).Result)
	require.NoError(t, unsubMsgRep())
	require.NoError(t, msgBus.Close())
}

func TestTimeoutMiddleware_EnforcesDeadline(t *testing.T) {
	t.Parallel()

	h := messaging.TimeoutMiddleware(20 * time.Millisecond)(messaging.MessageHandlerFn[messaging.Message](
		func(ctx context.Context, _ messaging.Message) error {
			<-ctx.Done()
			return ctx.Err()
		},
	))

	err := h.Handle(t.Context(), messaging.NewMessage("slow"))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestDefaultErrorHandlerAndErrorTypes(t *testing.T) {
	t.Parallel()

	// Should not panic with nil or non-nil message.
	messaging.DefaultErrorHandler.Handle(nil, errors.New("nil msg err"))
	messaging.DefaultErrorHandler.Handle(messaging.NewMessage("t", messaging.WithID("1")), errors.New("some err"))

	require.Contains(t, (messaging.InvalidMessageTypeError{Expected: "A", Actual: "B"}).Error(), "expected \"A\"")
	require.Contains(t, (messaging.NoHandlersForMessageError{MessageType: "foo"}).Error(), "foo")
}
