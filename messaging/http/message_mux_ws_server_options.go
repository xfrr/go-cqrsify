package messaginghttp

import "net/http"

type MessageWebsocketServerOption func(*MessageWebsocketServer)

// WithWebsocketErrorHandler sets a custom error handler for websocket errors.
func WithWebsocketErrorHandler(h func(error)) MessageWebsocketServerOption {
	return func(s *MessageWebsocketServer) {
		if h != nil {
			s.errorHandler = h
		}
	}
}

// WithWebsocketCheckOrigin sets a custom origin check function for WebSocket upgrades.
// By default, gorilla/websocket enforces same-origin requests.
func WithWebsocketCheckOrigin(fn func(r *http.Request) bool) MessageWebsocketServerOption {
	return func(s *MessageWebsocketServer) {
		s.upgrader.CheckOrigin = fn
	}
}
