package messaginghttp

import (
	"context"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
)

const httpMethodQuery = "QUERY"

type QueryGINServer struct {
	cfg    ServerConfig
	h      *QueryHandler
	mu     sync.Mutex
	srv    *http.Server
	engine *gin.Engine
}

// NewQueryGINServer creates a new QueryGINServer with the given QueryHandler and options.
func NewQueryGINServer(handler *QueryHandler, engine *gin.Engine, opts ...ServerOption) *QueryGINServer {
	cfg := defaultServerConfig()
	for _, opt := range opts {
		opt(&cfg)
	}

	return &QueryGINServer{h: handler, cfg: cfg, engine: engine}
}

func (s *QueryGINServer) ListenAndServe(addr string) error {
	handler := gin.WrapH(s.h)
	s.engine.Handle(http.MethodPost, "/queries", handler)
	s.engine.Handle(httpMethodQuery, "/queries", handler)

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
func (s *QueryGINServer) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Shutdown(ctx)
	}
	return nil
}

func (s *QueryGINServer) Close() error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Close()
	}
	return nil
}
