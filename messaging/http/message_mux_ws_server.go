package messaginghttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/xfrr/go-cqrsify/messaging"
	"github.com/xfrr/go-cqrsify/pkg/apix"
	"github.com/xfrr/go-cqrsify/pkg/multierror"
)

const (
	// defaultReadBufferSize is the size of the read buffer used when upgrading the HTTP connection to a WebSocket connection.
	defaultReadBufferSize = 1024
	// defaultWriteBufferSize is the size of the write buffer used when upgrading the HTTP connection to a WebSocket connection.
	defaultWriteBufferSize = 1024
	// defaultWriteWait is the time allowed to write a message to the peer.
	defaultWriteWait = 10 * time.Second
	// defaultCloseDeadline is the time allowed to close the connection gracefully.
	defaultCloseDeadline = 15 * time.Second
	// defaultPongWait is the time allowed to read the next pong message from the peer.
	defaultPongWait = 60 * time.Second
	// defaultPingPeriod is the period at which pings are sent to the peer. It must be less than pongWait.
	defaultPingPeriod = (defaultPongWait * 9) / 10
	// defaultMaxMessageSize is the maximum message size allowed from peer.
	defaultMaxMessageSize = 5120 // 5KB
)

// MessageWebsocketServer allows receiving Messages over WebSocket connections
// and dispatching them to a MessagePublisher (e.g., CommandBus or EventBus).
type MessageWebsocketServer struct {
	handler      *MessageHandler
	upgrader     websocket.Upgrader
	errorHandler func(error)

	mu      sync.Mutex
	closed  bool
	clients map[*websocket.Conn]*wsClient
	wg      sync.WaitGroup
}

type wsClient struct {
	conn *websocket.Conn
	//nolint:containedctx // per-connection lifecycle context canceled on disconnect or server close
	ctx    context.Context
	cancel context.CancelFunc
	send   chan messaging.Message
}

// NewMessageWebsocketServer creates a new MessageWebsocketServer with the given
// MessagePublisher and optional configuration.
func NewMessageWebsocketServer(publisher messaging.MessagePublisher, opts ...MessageWebsocketServerOption) *MessageWebsocketServer {
	handler := NewMessageHandler(publisher)
	return newMessageWebsocketServer(handler, opts...)
}

func newMessageWebsocketServer(handler *MessageHandler, opts ...MessageWebsocketServerOption) *MessageWebsocketServer {
	wsServer := &MessageWebsocketServer{
		handler:      handler,
		errorHandler: func(_ error) {},
		clients:      make(map[*websocket.Conn]*wsClient),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  defaultReadBufferSize,
			WriteBufferSize: defaultWriteBufferSize,
			// CheckOrigin left nil to use gorilla/websocket's safe same-origin default.
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(wsServer)
		}
	}

	return wsServer
}

// Handler returns the underlying MessageHandler for registering decoders and options.
func (s *MessageWebsocketServer) Handler() *MessageHandler {
	return s.handler
}

// ServeHTTP implements http.Handler.
func (s *MessageWebsocketServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	s.mu.Unlock()

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.errorHandler(err)
		return
	}

	sessionCtx, cancel := context.WithCancel(context.Background())
	c := &wsClient{
		conn:   conn,
		ctx:    sessionCtx,
		cancel: cancel,
		send:   make(chan messaging.Message),
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		_ = conn.Close()
		return
	}
	s.clients[conn] = c
	s.wg.Add(2)
	s.mu.Unlock()

	go s.readPump(c)
	go s.writePump(c)
}

func (s *MessageWebsocketServer) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	clients := make([]*wsClient, 0, len(s.clients))
	for _, c := range s.clients {
		clients = append(clients, c)
	}
	clear(s.clients)
	s.mu.Unlock()

	multierr := multierror.New()
	for _, c := range clients {
		c.cancel()
		if err := c.conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			multierr.Append(err)
		}
	}

	s.wg.Wait()
	return multierr.ErrorOrNil()
}

func (s *MessageWebsocketServer) removeClient(conn *websocket.Conn) {
	s.mu.Lock()
	delete(s.clients, conn)
	s.mu.Unlock()
}

func (s *MessageWebsocketServer) readPump(c *wsClient) {
	defer func() {
		c.cancel()
		s.removeClient(c.conn)
		_ = c.conn.Close()
		s.wg.Done()
	}()

	c.conn.SetReadLimit(defaultMaxMessageSize)
	if err := c.conn.SetReadDeadline(time.Now().Add(defaultPongWait)); err != nil {
		s.errorHandler(err)
		return
	}

	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(defaultPongWait))
	})

	for {
		_, payload, readErr := c.conn.ReadMessage()
		if readErr != nil {
			if websocket.IsUnexpectedCloseError(
				readErr,
				websocket.CloseNormalClosure,
				websocket.CloseGoingAway,
				websocket.CloseAbnormalClosure) {
				s.errorHandler(readErr)
			}
			return
		}

		if err := s.handleMessage(c.ctx, payload); err != nil {
			s.errorHandler(err)
		}
	}
}

func (s *MessageWebsocketServer) handleMessage(ctx context.Context, payload []byte) error {
	if s.handler == nil || s.handler.messagePublisher == nil {
		return errors.New("no message bus configured")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set(apix.ContentTypeHeaderKey, apix.ContentTypeJSONAPI.String())

	if s.handler.messageValidator != nil {
		if problem := s.handler.messageValidator.Validate(ctx, req); problem != nil {
			return fmt.Errorf("validation failed (%d): %s", problem.Status, problem.Detail)
		}
	}

	msg, problem := s.handler.decodeMessageFromHTTPRequest(req)
	if problem != nil {
		return fmt.Errorf("decode failed (%d): %s", problem.Status, problem.Detail)
	}

	return s.handler.messagePublisher.Publish(ctx, msg)
}

func (s *MessageWebsocketServer) writePump(c *wsClient) {
	ticker := time.NewTicker(defaultPingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
		s.wg.Done()
	}()

	for {
		select {
		case <-c.ctx.Done():
			_ = c.conn.WriteControl(
				websocket.CloseMessage,
				websocket.FormatCloseMessage(
					websocket.CloseNormalClosure,
					"Server is shutting down",
				),
				time.Now().Add(defaultCloseDeadline),
			)
			return
		case <-ticker.C:
			if err := c.conn.SetWriteDeadline(time.Now().Add(defaultWriteWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
