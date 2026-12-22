package observability

import (
	"context"
	"log/slog"
	"time"
)

type spanKey struct{}

// Span is a lightweight tracing span. The default implementation only logs
// span completion at debug level; wiring a full OpenTelemetry SDK is left as
// an integration point (see README, "Tracing").
type Span struct {
	Name    string
	Start   time.Time
	Enabled bool
	logger  *slog.Logger
}

// Tracer creates spans for upstream provider calls, recording persistence,
// transcript compilation, and replay execution.
type Tracer struct {
	Enabled bool
	logger  *slog.Logger
}

// NewTracer builds a tracer.
func NewTracer(enabled bool, logger *slog.Logger) *Tracer {
	return &Tracer{Enabled: enabled, logger: logger}
}

// Start begins a span and returns a context carrying it.
func (t *Tracer) Start(ctx context.Context, name string) (context.Context, *Span) {
	s := &Span{Name: name, Start: time.Now(), Enabled: t.Enabled, logger: t.logger}
	return context.WithValue(ctx, spanKey{}, s), s
}

// End completes the span, recording the error outcome when non-nil.
func (s *Span) End(err error) {
	if s == nil || !s.Enabled || s.logger == nil {
		return
	}
	attrs := []any{"span", s.Name, "duration_ms", time.Since(s.Start).Milliseconds()}
	if err != nil {
		attrs = append(attrs, "error", err.Error())
		s.logger.Debug("span completed", attrs...)
		return
	}
	s.logger.Debug("span completed", attrs...)
}

// FromContext returns the span attached to ctx, if any.
func FromContext(ctx context.Context) *Span {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(spanKey{}).(*Span)
	return s
}
