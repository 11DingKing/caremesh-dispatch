package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/audit"
	"github.com/11DingKing/caremesh-dispatch/internal/auth"
	"github.com/11DingKing/caremesh-dispatch/internal/clock"
	"github.com/11DingKing/caremesh-dispatch/internal/config"
	"github.com/11DingKing/caremesh-dispatch/internal/dispatch"
	"github.com/11DingKing/caremesh-dispatch/internal/domain"
	"github.com/11DingKing/caremesh-dispatch/internal/execution"
	"github.com/11DingKing/caremesh-dispatch/internal/httpapi"
	"github.com/11DingKing/caremesh-dispatch/internal/middleware"
	"github.com/11DingKing/caremesh-dispatch/internal/service"
	"github.com/11DingKing/caremesh-dispatch/internal/storage"
	"github.com/11DingKing/caremesh-dispatch/internal/worker"
)

type App struct {
	Config      config.Config
	Store       *storage.Store
	Server      *http.Server
	Worker      *worker.Worker
	Coordinator *execution.Coordinator
	Logger      *slog.Logger
}

func Build(ctx context.Context, cfg config.Config) (*App, error) {
	logger := newLogger(cfg.LogLevel)
	store, err := storage.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return nil, err
	}
	current := clock.Real{}
	if cfg.SeedDemo {
		if err := SeedDevelopment(ctx, store, current.Now()); err != nil {
			store.Close()
			return nil, fmt.Errorf("seed development data: %w", err)
		}
	}
	recorder := audit.New(store, current.Now)
	authService := auth.New(store, current, cfg.SessionTTL, recorder)
	coordinator := execution.NewCoordinator(ctx)
	requestService := service.NewRequests(store, current, coordinator)
	dispatchService := dispatch.New(store, current, coordinator)
	mw := middleware.New(authService, logger)
	api := httpapi.New(authService, requestService, dispatchService, store, mw, cfg.MaxBodyBytes)
	server := &http.Server{Addr: cfg.Address, Handler: api.Handler(), ReadTimeout: cfg.ReadTimeout, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: cfg.WriteTimeout, IdleTimeout: 60 * time.Second}
	jobWorker := worker.New(store, current, "caremesh-main", cfg.WorkerInterval, cfg.WorkerLease, logger)
	handler := worker.NewOperationsHandler(store, logger)
	for _, kind := range []domain.JobKind{domain.JobNotify, domain.JobCompensate, domain.JobReschedule, domain.JobHumanEscalate} {
		if err := jobWorker.Register(kind, handler); err != nil {
			store.Close()
			return nil, err
		}
	}
	return &App{Config: cfg, Store: store, Server: server, Worker: jobWorker, Coordinator: coordinator, Logger: logger}, nil
}

func (a *App) Close(ctx context.Context) error {
	serverErr := a.Server.Shutdown(ctx)
	storeErr := a.Store.Close()
	if serverErr != nil {
		return serverErr
	}
	return storeErr
}

func newLogger(level string) *slog.Logger {
	selected := slog.LevelInfo
	switch level {
	case "debug":
		selected = slog.LevelDebug
	case "warn":
		selected = slog.LevelWarn
	case "error":
		selected = slog.LevelError
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: selected}))
}
