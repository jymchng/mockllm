// Package app wires configuration, storage, services, and the HTTP server
// into a runnable MockLLM application.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jymchng/mockllm/internal/config"
	"github.com/jymchng/mockllm/internal/observability"
	"github.com/jymchng/mockllm/internal/proxy"
	"github.com/jymchng/mockllm/internal/recording"
	"github.com/jymchng/mockllm/internal/replay"
	"github.com/jymchng/mockllm/internal/server"
	"github.com/jymchng/mockllm/internal/storage"
	"github.com/jymchng/mockllm/internal/storage/blobs"
	"github.com/jymchng/mockllm/internal/storage/memstore"
	"github.com/jymchng/mockllm/internal/storage/postgres"
	"github.com/jymchng/mockllm/internal/storage/sqlite"
	"github.com/jymchng/mockllm/internal/transcript"
)

var (
	errMissingDSN    = errors.New("database.dsn is required for the postgres driver")
	errUnknownDriver = errors.New("unknown database driver")
)

// App is the assembled MockLLM application.
type App struct {
	Cfg        *config.Config
	Log        *slog.Logger
	Metrics    *observability.Metrics
	Tracer     *observability.Tracer
	Store      storage.Store
	Blobs      storage.BlobStore
	Recording  *recording.Service
	Transcript *transcript.Service
	Replay     *replay.Service
	Server     *server.Server
	Router     http.Handler
}

// New builds the full application from configuration.
func New(cfg *config.Config) (*App, error) {
	log := observability.NewLogger(cfg.Observability.LogLevel, cfg.Observability.Logging)
	metrics := observability.NewMetrics(cfg.Observability.Metrics)
	tracer := observability.NewTracer(cfg.Observability.Tracing, log)

	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}

	var (
		store storage.Store
		err   error
	)
	switch cfg.Database.Driver {
	case config.DriverSQLite:
		store, err = sqlite.New(cfg.Database.EffectiveDSN(), cfg.Database.MaxOpenConnections, cfg.Database.MaxIdleConnections, log)
	case config.DriverPostgres:
		dsn := cfg.Database.EffectiveDSN()
		if dsn == "" {
			log.Error("database.dsn (or DATABASE_URL via MOCKLLM_DATABASE__DSN) is required for the postgres driver")
			return nil, errMissingDSN
		}
		store, err = postgres.New(dsn, cfg.Database.MaxOpenConnections, cfg.Database.MaxIdleConnections, log)
	case config.DriverMemory:
		store = memstore.New()
	default:
		return nil, errUnknownDriver
	}
	if err != nil {
		return nil, err
	}

	var bl storage.BlobStore
	if cfg.BlobStorage.Driver == config.DriverLocalFS {
		bl, err = blobs.NewLocal(cfg.BlobStorage.Path)
	} else {
		bl = blobs.NewMemory()
	}
	if err != nil {
		store.Close()
		return nil, err
	}

	// Interactions left active by a previous run were interrupted (PRD 19.4):
	// mark them incomplete so they are identifiable after restart.
	if err := store.MarkActiveRecordingsIncomplete(context.Background(), "recording interrupted by restart"); err != nil {
		log.Warn("could not recover recording states after restart", "error", err)
	}

	recSvc := recording.NewService(cfg, log, metrics, tracer, store, bl)
	recSvc.Start()
	trSvc := transcript.NewService(cfg, log, metrics, store, bl)
	clients := proxy.NewClients(cfg)
	replaySvc := replay.NewService(cfg, log, metrics, tracer, store, clients, trSvc)
	proxyHandler := proxy.NewHandler(cfg, log, metrics, tracer, recSvc, clients)

	router := server.BuildRouter(&server.Deps{
		Cfg:        cfg,
		Log:        log,
		Metrics:    metrics,
		Store:      store,
		Recording:  recSvc,
		Transcript: trSvc,
		Replay:     replaySvc,
		Proxy:      proxyHandler,
		Ready: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return store.Ping(ctx)
		},
	})
	srv := server.New(cfg, router, log)

	return &App{
		Cfg:        cfg,
		Log:        log,
		Metrics:    metrics,
		Tracer:     tracer,
		Store:      store,
		Blobs:      bl,
		Recording:  recSvc,
		Transcript: trSvc,
		Replay:     replaySvc,
		Server:     srv,
		Router:     router,
	}, nil
}

// Close performs graceful shutdown: stop accepting requests, drain the
// capture queue, mark interrupted recordings, and close storage
// (PRD section 19.4).
func (a *App) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), a.Cfg.Server.ShutdownTimeout)
	defer cancel()
	if err := a.Server.Shutdown(ctx); err != nil {
		a.Log.Warn("http shutdown", "error", err)
	}
	drainCtx, drainCancel := context.WithTimeout(context.Background(), a.Cfg.Server.ShutdownTimeout)
	defer drainCancel()
	if err := a.Recording.Shutdown(drainCtx); err != nil {
		a.Log.Warn("recording capture queue drain", "error", err)
	}
	if err := a.Store.MarkActiveRecordingsIncomplete(context.Background(), "recording interrupted by shutdown"); err != nil {
		a.Log.Warn("mark incomplete recordings", "error", err)
	}
	return a.Store.Close()
}
