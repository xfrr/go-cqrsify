package messaginggin

import (
	"context"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	messaginghttp "github.com/xfrr/go-cqrsify/messaging/http"
)

const defaultCommandRoute = "/commands"

// CommandServer mounts a messaginghttp.CommandHandler on a Gin engine.
type CommandServer struct {
	cfg    ServerConfig
	h      *messaginghttp.CommandHandler
	mu     sync.Mutex
	srv    *http.Server
	engine *gin.Engine
}

// NewCommandServer creates a new CommandServer with the given CommandHandler and Gin engine.
func NewCommandServer(handler *messaginghttp.CommandHandler, engine *gin.Engine, opts ...ServerOption) *CommandServer {
	cfg := defaultServerConfig(defaultCommandRoute)
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return &CommandServer{h: handler, cfg: cfg, engine: engine}
}

func (s *CommandServer) ListenAndServe(addr string) error {
	s.engine.POST(s.cfg.Route, gin.WrapH(s.h))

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
func (s *CommandServer) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Shutdown(ctx)
	}
	return nil
}

func (s *CommandServer) Close() error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Close()
	}
	return nil
}
