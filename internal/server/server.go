// Package server provides the HTTP server: routing, middleware, health
// endpoints, and graceful shutdown.
package server

import (
	"context"
	"log/slog"

	"github.com/jymchng/mockllm/internal/config"
	"net/http"
)

// Server wraps net/http with MockLLM lifecycle helpers.
type Server struct {
	http *http.Server
	log  *slog.Logger
}

// New builds the HTTP server from configuration.
func New(cfg *config.Config, handler http.Handler, log *slog.Logger) *Server {
	return &Server{
		http: &http.Server{
			Addr:         cfg.Server.Host + ":" + itoa(cfg.Server.Port),
			Handler:      handler,
			ReadTimeout:  cfg.Server.ReadTimeout,
			WriteTimeout: cfg.Server.WriteTimeout, // 0 = no timeout: required for streaming
			IdleTimeout:  cfg.Server.IdleTimeout,
		},
		log: log,
	}
}

// Run blocks serving until Shutdown is called.
func (s *Server) Run() error {
	s.log.Info("mockllm server listening", "addr", s.http.Addr)
	err := s.http.ListenAndServe()
	if err != nil && err.Error() == "http: Server closed" {
		return nil
	}
	return err
}

// Shutdown gracefully stops accepting connections and waits for in-flight
// requests (PRD section 19.4).
func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [12]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
