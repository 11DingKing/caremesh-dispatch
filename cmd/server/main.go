package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"

	"github.com/11DingKing/caremesh-dispatch/internal/bootstrap"
	"github.com/11DingKing/caremesh-dispatch/internal/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load configuration: %v", err)
	}
	root, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	app, err := bootstrap.Build(root, cfg)
	if err != nil {
		log.Fatalf("build application: %v", err)
	}
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Worker.Run(root) }()
	serverDone := make(chan error, 1)
	go func() {
		app.Logger.Info("caremesh server starting", "address", cfg.Address)
		serverDone <- app.Server.ListenAndServe()
	}()
	select {
	case <-root.Done():
		app.Logger.Info("shutdown signal received")
	case err := <-workerDone:
		if err != nil && !errors.Is(err, context.Canceled) {
			app.Logger.Error("worker stopped", "error", err)
		}
		stop()
	case err := <-serverDone:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			app.Logger.Error("server stopped", "error", err)
		}
		stop()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), cfg.ShutdownWait)
	defer cancel()
	if err := app.Close(shutdown); err != nil {
		app.Logger.Error("shutdown failed", "error", err)
	}
}
