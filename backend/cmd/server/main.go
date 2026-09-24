package main

import (
	"context"
	"embed"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kifiya/recon/internal/api"
	"github.com/kifiya/recon/internal/config"
	"github.com/kifiya/recon/internal/db"
	"github.com/kifiya/recon/internal/repository"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	cfg := config.Load()
	ctx := context.Background()

	if err := db.RunMigrations(cfg.DatabaseURL, migrations); err != nil {
		log.Fatalf("migrations: %v", err)
	}

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("db connect: %v", err)
	}
	defer pool.Close()

	store := repository.New(pool)
	server := api.NewServer(cfg, store)
	if err := server.InitDefaultRules(ctx); err != nil {
		log.Printf("warn: init default rules: %v", err)
	}
	if err := server.InitDefaultMappings(ctx); err != nil {
		log.Printf("warn: init default mappings: %v", err)
	}

	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      server.Router(),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 120 * time.Second,
	}

	go func() {
		log.Printf("listening on :%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
