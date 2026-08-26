package config

import (
	"os"
	"testing"
	"time"
)

func clearConfigEnv(t *testing.T) {
	t.Helper()
	keys := []string{"CAREMESH_ADDR", "CAREMESH_DATABASE", "CAREMESH_SESSION_TTL", "CAREMESH_WORKER_INTERVAL", "CAREMESH_WORKER_LEASE", "CAREMESH_MAX_BODY_BYTES", "CAREMESH_LOG_LEVEL", "CAREMESH_SEED_DEMO"}
	for _, key := range keys {
		original, ok := os.LookupEnv(key)
		_ = os.Unsetenv(key)
		t.Cleanup(func() {
			if ok {
				_ = os.Setenv(key, original)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func TestLoadDefaults(t *testing.T) {
	clearConfigEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != ":8080" {
		t.Errorf("address=%q", cfg.Address)
	}
	if cfg.DatabasePath != "./caremesh.db" {
		t.Errorf("database=%q", cfg.DatabasePath)
	}
	if cfg.SessionTTL != 8*time.Hour {
		t.Errorf("ttl=%v", cfg.SessionTTL)
	}
	if cfg.WorkerInterval != 2*time.Second {
		t.Errorf("interval=%v", cfg.WorkerInterval)
	}
	if cfg.WorkerLease != 30*time.Second {
		t.Errorf("lease=%v", cfg.WorkerLease)
	}
	if cfg.MaxBodyBytes != 1<<20 {
		t.Errorf("max body=%d", cfg.MaxBodyBytes)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("log level=%q", cfg.LogLevel)
	}
}

func TestLoadOverrides(t *testing.T) {
	clearConfigEnv(t)
	values := map[string]string{"CAREMESH_ADDR": "127.0.0.1:9090", "CAREMESH_DATABASE": "/tmp/caremesh-test.db", "CAREMESH_SESSION_TTL": "45m", "CAREMESH_WORKER_INTERVAL": "250ms", "CAREMESH_WORKER_LEASE": "2s", "CAREMESH_MAX_BODY_BYTES": "2048", "CAREMESH_LOG_LEVEL": "DEBUG", "CAREMESH_SEED_DEMO": "true"}
	for key, value := range values {
		t.Setenv(key, value)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "127.0.0.1:9090" || cfg.DatabasePath != "/tmp/caremesh-test.db" {
		t.Fatalf("config=%#v", cfg)
	}
	if cfg.SessionTTL != 45*time.Minute || cfg.WorkerInterval != 250*time.Millisecond || cfg.WorkerLease != 2*time.Second {
		t.Fatalf("durations=%#v", cfg)
	}
	if cfg.MaxBodyBytes != 2048 || cfg.LogLevel != "debug" || !cfg.SeedDemo {
		t.Fatalf("limits=%#v", cfg)
	}
}

func TestLoadRejectsInvalidDuration(t *testing.T) {
	for _, tc := range []struct{ key, value string }{{"CAREMESH_SESSION_TTL", "never"}, {"CAREMESH_SESSION_TTL", "0s"}, {"CAREMESH_WORKER_INTERVAL", "-1s"}, {"CAREMESH_WORKER_LEASE", "bad"}} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestLoadRejectsLeaseShorterThanInterval(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("CAREMESH_WORKER_INTERVAL", "5s")
	t.Setenv("CAREMESH_WORKER_LEASE", "5s")
	if _, err := Load(); err == nil {
		t.Fatal("equal lease accepted")
	}
	t.Setenv("CAREMESH_WORKER_LEASE", "4s")
	if _, err := Load(); err == nil {
		t.Fatal("short lease accepted")
	}
}

func TestLoadRejectsInvalidBodyLimit(t *testing.T) {
	for _, value := range []string{"text", "-1", "0", "1000"} {
		t.Run(value, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv("CAREMESH_MAX_BODY_BYTES", value)
			if _, err := Load(); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestLoadRejectsEmptyRequiredValues(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("CAREMESH_ADDR", "")
	if _, err := Load(); err == nil {
		t.Fatal("empty address accepted")
	}
	clearConfigEnv(t)
	t.Setenv("CAREMESH_DATABASE", "")
	if _, err := Load(); err == nil {
		t.Fatal("empty database accepted")
	}
}
