package database

import (
	"context"
	"fmt"
	"time"

	"metrofind/internal/pg"
)

func Connect(ctx context.Context, databaseURL string) (*pg.Pool, error) {
	cfg, err := pg.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 4

	var lastErr error
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		pool, err := pg.Connect(ctx, cfg)
		if err == nil {
			return pool, nil
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(750 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("connect to PostgreSQL after retries: %w", lastErr)
}
