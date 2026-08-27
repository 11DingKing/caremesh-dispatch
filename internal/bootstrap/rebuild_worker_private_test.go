package bootstrap_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/bootstrap"
	"github.com/11DingKing/caremesh-dispatch/internal/config"
)

func TestAppRebuildUsesFreshWorker(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{
		Address:        ":0",
		DatabasePath:   filepath.Join(t.TempDir(), "caremesh.db"),
		SessionTTL:     time.Hour,
		WorkerInterval: time.Second,
		WorkerLease:    10 * time.Second,
		ShutdownWait:   time.Second,
		ReadTimeout:    time.Second,
		WriteTimeout:   time.Second,
		MaxBodyBytes:   1 << 20,
		LogLevel:       "error",
	}

	first, err := bootstrap.Build(ctx, cfg)
	if err != nil {
		t.Fatalf("build first application: %v", err)
	}
	firstWorker := first.Worker
	if err := first.Close(ctx); err != nil {
		t.Fatalf("close first application: %v", err)
	}

	second, err := bootstrap.Build(ctx, cfg)
	if err != nil {
		t.Fatalf("rebuild application on the same database: %v", err)
	}
	t.Cleanup(func() { _ = second.Close(context.Background()) })
	if second.Worker == firstWorker {
		t.Fatal("rebuilt application reused the previous worker instance")
	}
	if err := second.Store.Ready(ctx); err != nil {
		t.Fatalf("rebuilt application store is not ready: %v", err)
	}
}
