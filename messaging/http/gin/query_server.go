package messaginggin

import (
	"context"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	messaginghttp "github.com/xfrr/go-cqrsify/messaging/http"
)

const (
	httpMethodQuery   = "QUERY"
	defaultQueryRoute = "/queries"
)

// QueryServer mounts a messaginghttp.QueryHandler on a Gin engine supporting POST and QUERY.
type QueryServer struct {
	cfg    ServerConfig
	h      *messaginghttp.QueryHandler
	mu     sync.Mutex
	srv    *http.Server
	engine *gin.Engine
}

// NewQueryServer creates a new QueryServer with the given QueryHandler and Gin engine.
func NewQueryServer(handler *messaginghttp.QueryHandler, engine *gin.Engine, opts ...ServerOption) *QueryServer {
	cfg := defaultServerConfig(defaultQueryRoute)
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	return &QueryServer{h: handler, cfg: cfg, engine: engine}
}

func (s *QueryServer) ListenAndServe(addr string) error {
	handler := gin.WrapH(s.h)
	s.engine.Handle(http.MethodPost, s.cfg.Route, handler)
	s.engine.Handle(httpMethodQuery, s.cfg.Route, handler)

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
func (s *QueryServer) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Shutdown(ctx)
	}
	return nil
}

func (s *QueryServer) Close() error {
	s.mu.Lock()
	srv := s.srv
	s.mu.Unlock()

	if srv != nil {
		return srv.Close()
	}
	return nil
}
