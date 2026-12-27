package messaginghttp_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
	messaginghttp "github.com/xfrr/go-cqrsify/messaging/http"
	messagingmock "github.com/xfrr/go-cqrsify/messaging/mock"
	"github.com/xfrr/go-cqrsify/pkg/apix"
)

type testQueryReplyMsg struct {
	messaging.BaseQueryReply
	Name string
}

func TestMessageWithReplyHandler_EndToEndAndErrors(t *testing.T) {
	t.Parallel()

	pub := &messagingmock.MessagePublisherReplier{
		PublishRequestFunc: func(_ context.Context, msg messaging.Message) (messaging.Message, error) {
			if msg.MessageType() == "fail.req" {
				return nil, errors.New("secret db error")
			}
			return testQueryReplyMsg{
				BaseQueryReply: messaging.NewMessage("get.user.reply", messaging.WithID("u-1")),
				Name:           "Alice",
			}, nil
		},
	}

	h := messaginghttp.NewMessageWithReplyHandler(pub, messaginghttp.WithHandlerOptions(messaginghttp.WithMaxBodyBytes(512)))

	// Register query decoder & reply encoder
	err := messaginghttp.RegisterJSONAPIQueryDecoder(h, "get.user",
		func(_ context.Context, sd apix.SingleDocument[struct{}]) (messaging.Query, error) {
			return messaginghttp.CreateBaseQueryFromSingleDocument("get.user", sd), nil
		},
	)
	require.NoError(t, err)

	err = messaginghttp.RegisterJSONAPIQueryDecoder(h, "fail.req",
		func(_ context.Context, sd apix.SingleDocument[struct{}]) (messaging.Query, error) {
			return messaginghttp.CreateBaseQueryFromSingleDocument("fail.req", sd), nil
		},
	)
	require.NoError(t, err)

	err = messaginghttp.RegisterManyDocumentMessageEncoder(h, "get.user.reply",
		func(_ context.Context, r testQueryReplyMsg) (apix.ManyDocument[map[string]string], error) {
			return apix.ManyDocument[map[string]string]{
				Data: []apix.Resource[map[string]string]{
					{Type: "user", ID: r.MessageID(), Attributes: map[string]string{"name": r.Name}},
				},
			}, nil
		},
	)
	require.NoError(t, err)

	// 1) Success -> 200 OK with encoded JSON:API body
	rr := httptest.NewRecorder()
	req := newJSONAPIRequest(t, []byte(`{"data":{"type":"get.user","id":"u-1","attributes":{}}}`))
	h.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), `"Alice"`)

	// 2) PublishRequest error -> 500 without leaking raw internal error
	rrErr := httptest.NewRecorder()
	reqErr := newJSONAPIRequest(t, []byte(`{"data":{"type":"fail.req","id":"u-2","attributes":{}}}`))
	h.ServeHTTP(rrErr, reqErr)
	require.Equal(t, http.StatusInternalServerError, rrErr.Code)
	require.NotContains(t, rrErr.Body.String(), "secret db error")

	// 3) Body too large -> 413 Payload Too Large
	small := messaginghttp.NewMessageWithReplyHandler(pub, messaginghttp.WithHandlerOptions(messaginghttp.WithMaxBodyBytes(10)))
	rrLarge := httptest.NewRecorder()
	reqLarge := newJSONAPIRequest(t, []byte(`{"data":{"type":"get.user","attributes":{"x":"too long"}}}`))
	small.ServeHTTP(rrLarge, reqLarge)
	require.Equal(t, http.StatusRequestEntityTooLarge, rrLarge.Code)
}

func TestCommandAndQueryHandlers_WrappersAndGinServers(t *testing.T) {
	t.Parallel()

	cmdBus := messaging.NewInMemoryCommandBus(messaging.ConfigureInMemoryMessageBusSubjects("create.item"))
	var dispatchedID string
	_, err := cmdBus.Subscribe(t.Context(), messaging.MessageHandlerFn[messaging.Command](func(_ context.Context, cmd messaging.Command) error {
		dispatchedID = cmd.CommandID()
		return nil
	}))
	require.NoError(t, err)

	cmdHandler := messaginghttp.NewCommandHandler(cmdBus)
	require.NoError(t, messaginghttp.RegisterJSONAPICommandDecoder(cmdHandler, "create.item",
		func(_ context.Context, sd apix.SingleDocument[struct{}]) (messaging.Command, error) {
			return messaginghttp.CreateBaseCommandFromSingleDocument("create.item", sd), nil
		},
	))

	rr := httptest.NewRecorder()
	req := newJSONAPIRequest(t, []byte(`{"data":{"type":"create.item","id":"item-7","attributes":{}}}`))
	cmdHandler.ServeHTTP(rr, req)
	require.Equal(t, http.StatusAccepted, rr.Code)
	require.Equal(t, "item-7", dispatchedID)

	// Gin servers construct and Shutdown/Close cleanly even before ListenAndServe.
	gin.SetMode(gin.TestMode)
	cmdSrv := messaginghttp.NewCommandGINServer(
		cmdHandler,
		gin.New(),
		messaginghttp.WithReadTimeout(2*time.Second),
		messaginghttp.WithReadHeaderTimeout(time.Second),
		messaginghttp.WithWriteTimeout(2*time.Second),
		messaginghttp.WithIdleTimeout(5*time.Second),
	)
	require.NoError(t, cmdSrv.Shutdown(t.Context()))
	require.NoError(t, cmdSrv.Close())

	qryBus := messaging.NewInMemoryQueryBus(messaging.ConfigureInMemoryMessageBusSubjects("get.item"))
	qryHandler := messaginghttp.NewQueryHandler(qryBus)

	// Verify RegisterSingleDocumentMessageEncoder accepts arbitrary DTO attributes (A any).
	type itemDTO struct {
		Title string `json:"title"`
	}
	require.NoError(t, messaginghttp.RegisterSingleDocumentMessageEncoder(
		qryHandler,
		"get.item.reply",
		func(_ context.Context, r testQueryReplyMsg) (apix.SingleDocument[itemDTO], error) {
			return apix.NewSingleDocument("item", r.MessageID(), itemDTO{Title: r.Name}), nil
		},
	))

	qrySrv := messaginghttp.NewQueryGINServer(qryHandler, gin.New())
	require.NoError(t, qrySrv.Shutdown(t.Context()))
	require.NoError(t, qrySrv.Close())
}
