package messaginghttp

import (
	"context"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
)

type CommandGINServer struct {
	cfg    ServerConfig
	h      *MessageHandler
	mu     sync.Mutex
	srv    *http.Server
	engine *gin.Engine
}

// NewCommandGINServer creates a new CommandHTTPServer with the given CommandBus and options.
func NewCommandGINServer(handler *CommandHandler, engine *gin.Engine, opts ...ServerOption) *CommandGINServer {
	cfg := defaultServerConfig()
	for _, opt := range opts {
		opt(&cfg)
	}

	return &CommandGINServer{h: handler, cfg: cfg, engine: engine}
}

func (s *CommandGINServer) ListenAndServe(addr string) error {
	s.engine.POST("/commands", gin.WrapH(s.h))

	srv := &http.Server{
		Addr:              addr,
		Handler:           s.engine,
		ReadTimeout:       s.cfg.ReadTimeout,
		ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
		WriteTimeout:      s.cfg.WriteTimeout,
		IdleTimeout:       s.cfg.IdleTimeout,
	}

	s.mu.Lock()
	s.srv = srv
	s.mu.Unlock()

	return srv.ListenAndServe()
}

// Shutdown gracefully shuts down the server without interrupting active connections.
func (s *CommandGINServer) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Shutdown(ctx)
	}
	return nil
}

func (s *CommandGINServer) Close() error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Close()
	}
	return nil
}
