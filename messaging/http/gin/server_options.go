package messaginggin

import "time"

const (
	defaultServerReadHeaderTimeout = 5 * time.Second
	defaultServerReadTimeout       = 15 * time.Second
	defaultServerWriteTimeout      = 15 * time.Second
	defaultServerIdleTimeout       = 60 * time.Second
)

// ServerConfig configures timeouts and route path for Gin command/query servers.
type ServerConfig struct {
	Route             string
	ReadTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

func defaultServerConfig(defaultRoute string) ServerConfig {
	return ServerConfig{
		Route:             defaultRoute,
		ReadHeaderTimeout: defaultServerReadHeaderTimeout,
		ReadTimeout:       defaultServerReadTimeout,
		WriteTimeout:      defaultServerWriteTimeout,
		IdleTimeout:       defaultServerIdleTimeout,
	}
}

// ServerOption configures a Gin command or query server.
type ServerOption func(*ServerConfig)

// WithRoute sets the HTTP route path mounted on the Gin engine.
func WithRoute(route string) ServerOption {
	return func(c *ServerConfig) {
		if route != "" {
			c.Route = route
		}
	}
}

// WithReadTimeout sets the maximum duration for reading the entire request, including the body.
func WithReadTimeout(d time.Duration) ServerOption {
	return func(c *ServerConfig) {
		c.ReadTimeout = d
	}
}

// WithReadHeaderTimeout sets the amount of time allowed to read request headers.
func WithReadHeaderTimeout(d time.Duration) ServerOption {
	return func(c *ServerConfig) {
		c.ReadHeaderTimeout = d
	}
}

// WithWriteTimeout sets the maximum duration before timing out writes of the response.
func WithWriteTimeout(d time.Duration) ServerOption {
	return func(c *ServerConfig) {
		c.WriteTimeout = d
	}
}

// WithIdleTimeout sets the maximum amount of time to wait for the next request when keep-alives are enabled.
func WithIdleTimeout(d time.Duration) ServerOption {
	return func(c *ServerConfig) {
		c.IdleTimeout = d
	}
}
