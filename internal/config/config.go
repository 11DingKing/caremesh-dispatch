package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Address        string
	DatabasePath   string
	SessionTTL     time.Duration
	WorkerInterval time.Duration
	WorkerLease    time.Duration
	ShutdownWait   time.Duration
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
	MaxBodyBytes   int64
	LogLevel       string
	SeedDemo       bool
}

func Load() (Config, error) {
	cfg := Config{
		Address:        env("CAREMESH_ADDR", ":8080"),
		DatabasePath:   env("CAREMESH_DATABASE", "./caremesh.db"),
		SessionTTL:     8 * time.Hour,
		WorkerInterval: 2 * time.Second,
		WorkerLease:    30 * time.Second,
		ShutdownWait:   10 * time.Second,
		ReadTimeout:    10 * time.Second,
		WriteTimeout:   20 * time.Second,
		MaxBodyBytes:   1 << 20,
		LogLevel:       strings.ToLower(env("CAREMESH_LOG_LEVEL", "info")),
		SeedDemo:       false,
	}
	var err error
	if cfg.SessionTTL, err = duration("CAREMESH_SESSION_TTL", cfg.SessionTTL); err != nil {
		return Config{}, err
	}
	if cfg.WorkerInterval, err = duration("CAREMESH_WORKER_INTERVAL", cfg.WorkerInterval); err != nil {
		return Config{}, err
	}
	if cfg.WorkerLease, err = duration("CAREMESH_WORKER_LEASE", cfg.WorkerLease); err != nil {
		return Config{}, err
	}
	if raw := os.Getenv("CAREMESH_MAX_BODY_BYTES"); raw != "" {
		cfg.MaxBodyBytes, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || cfg.MaxBodyBytes < 1024 {
			return Config{}, fmt.Errorf("CAREMESH_MAX_BODY_BYTES: %w", errors.New("must be an integer of at least 1024"))
		}
	}
	if raw := os.Getenv("CAREMESH_SEED_DEMO"); raw != "" {
		cfg.SeedDemo, err = strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("CAREMESH_SEED_DEMO must be true or false")
		}
	}
	if strings.TrimSpace(cfg.Address) == "" {
		return Config{}, errors.New("CAREMESH_ADDR must not be empty")
	}
	if strings.TrimSpace(cfg.DatabasePath) == "" {
		return Config{}, errors.New("CAREMESH_DATABASE must not be empty")
	}
	if cfg.WorkerLease <= cfg.WorkerInterval {
		return Config{}, errors.New("worker lease must exceed poll interval")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func duration(key string, fallback time.Duration) (time.Duration, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", key)
	}
	return value, nil
}
