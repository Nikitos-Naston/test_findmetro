package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"metrofind/internal/config"
	"metrofind/internal/database"
	"metrofind/internal/metro"
	"metrofind/internal/repository"
	"metrofind/internal/search"
	"metrofind/internal/transport/httpapi"
)

func main() {
	logger := log.New(os.Stdout, "metrofind ", log.LstdFlags|log.LUTC)

	cfg, err := config.Load()
	if err != nil {
		logger.Fatal(err)
	}

	startupCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	metroGraph, err := metro.LoadDefault()
	if err != nil {
		logger.Fatalf("load metro graph: %v", err)
	}

	pool, err := database.Connect(startupCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Fatal(err)
	}
	defer pool.Close()

	if err := database.ApplyMigrations(startupCtx, pool); err != nil {
		logger.Fatalf("apply migrations: %v", err)
	}

	repo := repository.New(pool)
	if err := repo.SyncStations(startupCtx, metroGraph.Stations()); err != nil {
		logger.Fatalf("sync metro stations: %v", err)
	}

	api := httpapi.New(repo, search.New(metroGraph), metroGraph, cfg.StaticDir, logger)
	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           api.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		logger.Printf("server started at http://localhost:%s", cfg.Port)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatalf("http server: %v", err)
		}
	}()

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-signalCtx.Done()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Printf("graceful shutdown failed: %v", err)
	}
}
