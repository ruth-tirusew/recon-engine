package main

import (
	"embed"
	"log"

	"github.com/kifiya/recon/internal/config"
	"github.com/kifiya/recon/internal/db"
)

//go:embed migrations/*.sql
var migrations embed.FS

func main() {
	cfg := config.Load()
	if err := db.RunMigrations(cfg.DatabaseURL, migrations); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	log.Println("migrations applied")
}
