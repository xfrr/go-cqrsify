package messaginghttp_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xfrr/go-cqrsify/messaging"
	messaginghttp "github.com/xfrr/go-cqrsify/messaging/http"
	messagingmock "github.com/xfrr/go-cqrsify/messaging/mock"
	"github.com/xfrr/go-cqrsify/pkg/apix"
)

// pipeListener is an in-memory net.Listener backed by net.Pipe so WebSocket
// tests run deterministically without binding OS TCP sockets.
type pipeListener struct {
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		ch:     make(chan net.Conn),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}

func (l *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	c1, c2 := net.Pipe()
	select {
	case l.ch <- c2:
		return c1, nil
	case <-l.closed:
		_ = c1.Close()
		_ = c2.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = c1.Close()
		_ = c2.Close()
		return nil, ctx.Err()
	}
}

func startInMemoryWSServer(t *testing.T, h http.Handler) *websocket.Dialer {
	t.Helper()
	ln := newPipeListener()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		_ = srv.Serve(ln)
	}()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})
	return &websocket.Dialer{
		NetDialContext: ln.DialContext,
	}
}

func TestMessageWebsocketServer_ConcurrentClientsAndClose(t *testing.T) {
	t.Parallel()

	var received atomic.Int32
	done := make(chan struct{}, 2)

	pub := &messagingmock.MessagePublisher{
		PublishFunc: func(ctx context.Context, msgs ...messaging.Message) error {
			// Verify session context is active (not canceled after HTTP upgrade).
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if len(msgs) > 0 {
				received.Add(1)
				done <- struct{}{}
			}
			return nil
		},
	}

	wsSrv := messaginghttp.NewMessageWebsocketServer(pub)
	err := messaginghttp.RegisterJSONSingleDocumentMessageDecoder(
		wsSrv.Handler(),
		"ping",
		func(_ context.Context, _ apix.SingleDocument[struct{}]) (messaging.Message, error) {
			return &mockMessage{BaseMessage: messaging.NewMessage("ping")}, nil
		},
	)
	require.NoError(t, err)

	dialer := startInMemoryWSServer(t, wsSrv)

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, resp, dialErr := dialer.Dial("ws://127.0.0.1/", nil)
			if !assert.NoError(t, dialErr) {
				return
			}
			if resp != nil {
				_ = resp.Body.Close()
			}
			defer conn.Close()

			writeErr := conn.WriteMessage(websocket.TextMessage, []byte(`{"data":{"type":"ping","attributes":{}}}`))
			if !assert.NoError(t, writeErr) {
				return
			}

			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Errorf("timed out waiting for websocket message to be published")
			}
		}()
	}
	wg.Wait()

	require.Equal(t, int32(2), received.Load())
	require.NoError(t, wsSrv.Close())

	// Subsequent requests after Close must return 503.
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	wsSrv.ServeHTTP(rr, req)
	require.Equal(t, http.StatusServiceUnavailable, rr.Code)
}

func TestMessageWebsocketServer_RejectsCrossOriginByDefault(t *testing.T) {
	t.Parallel()

	pub := &messagingmock.MessagePublisher{}
	wsSrv := messaginghttp.NewMessageWebsocketServer(pub)
	defer wsSrv.Close()

	dialer := startInMemoryWSServer(t, wsSrv)
	headers := http.Header{"Origin": []string{"https://evil.example.com"}}

	_, resp, err := dialer.Dial("ws://127.0.0.1/", headers)
	require.Error(t, err)
	require.NotNil(t, resp)
	defer resp.Body.Close()
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
}
