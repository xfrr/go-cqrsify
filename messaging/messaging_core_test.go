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

	qryWithOpt := messaging.NewBaseQuery("q.get", messaging.WithID("q-99"))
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
	messaging.RegisterCommandHandlerTypedRouter(cmdRouter, "cmd.a",
		messaging.MessageHandlerFn[testCmd](func(_ context.Context, c testCmd) error {
			gotCmd = c.Value
			return nil
		}),
	)
	require.NoError(t, cmdRouter.Handle(t.Context(), testCmd{BaseCommand: messaging.NewBaseCommand("cmd.a"), Value: "ok"}))
	require.Equal(t, "ok", gotCmd)

	// Command router with reply
	cmdReplyRouter := messaging.NewCommandHandlerWithReplyTypedRouter()
	require.NoError(t, messaging.RegisterCommandHandlerWithReplyTypedRouter(cmdReplyRouter, "cmd.r",
		messaging.MessageHandlerWithReplyFn[testCmd, testReply](func(_ context.Context, c testCmd) (testReply, error) {
			return testReply{Result: "replied:" + c.Value}, nil
		}),
	))
	rep, err := cmdReplyRouter.Handle(t.Context(), testCmd{BaseCommand: messaging.NewBaseCommand("cmd.r"), Value: "hi"})
	require.NoError(t, err)
	gotCmdReply, ok := rep.(testReply)
	require.True(t, ok)
	require.Equal(t, "replied:hi", gotCmdReply.Result)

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
	cmdBus := messaging.NewInMemoryCommandBus(messaging.WithSubjects("cmd.h"))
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

	evtBus := messaging.NewInMemoryEventBus(messaging.WithSubjects("evt.h"))
	evtBus.Use(messaging.TimeoutMiddleware(time.Second))
	unsubEvt, err := messaging.RegisterEventHandler(t.Context(), evtBus,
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

	msgBus := messaging.NewInMemoryMessageBus(messaging.WithSubjects("msg.h"))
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
	gotMsgReply, ok := rMsg.(testReply)
	require.True(t, ok)
	require.Equal(t, "active", gotMsgReply.Result)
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

func TestBaseTypes_StrictIsolation(t *testing.T) {
	t.Parallel()

	var cmdMsg messaging.Message = messaging.NewBaseCommand("cmd.x")
	_, isCmd := cmdMsg.(messaging.Command)
	_, isEvt := cmdMsg.(messaging.Event)
	_, isQry := cmdMsg.(messaging.Query)
	require.True(t, isCmd)
	require.False(t, isEvt, "BaseCommand must not satisfy Event")
	require.False(t, isQry, "BaseCommand must not satisfy Query")

	var evtMsg messaging.Message = messaging.NewBaseEvent("evt.x")
	_, isCmd = evtMsg.(messaging.Command)
	_, isEvt = evtMsg.(messaging.Event)
	_, isQry = evtMsg.(messaging.Query)
	require.False(t, isCmd, "BaseEvent must not satisfy Command")
	require.True(t, isEvt)
	require.False(t, isQry, "BaseEvent must not satisfy Query")

	var qryMsg messaging.Message = messaging.NewBaseQuery("qry.x")
	_, isCmd = qryMsg.(messaging.Command)
	_, isEvt = qryMsg.(messaging.Event)
	_, isQry = qryMsg.(messaging.Query)
	require.False(t, isCmd, "BaseQuery must not satisfy Command")
	require.False(t, isEvt, "BaseQuery must not satisfy Event")
	require.True(t, isQry)
}

func TestBaseMessage_AutoUUIDAndMetadataImmutability(t *testing.T) {
	t.Parallel()

	m1 := messaging.NewMessage("auto.id")
	m2 := messaging.NewMessage("auto.id")
	require.NotEmpty(t, m1.MessageID())
	require.NotEmpty(t, m2.MessageID())
	require.NotEqual(t, m1.MessageID(), m2.MessageID())

	src := map[string]string{"k": "v"}
	m3 := messaging.NewMessage("meta.copy", messaging.WithMetadata(src))
	src["k"] = "mutated-caller"
	require.Equal(t, "v", m3.MessageMetadata()["k"])

	got := m3.MessageMetadata()
	got["k"] = "mutated-reader"
	require.Equal(t, "v", m3.MessageMetadata()["k"])
}
