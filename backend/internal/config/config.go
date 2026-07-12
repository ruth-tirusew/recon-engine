package config

import (
	"os"
	"strconv"
)

type Config struct {
	DatabaseURL         string
	Port                string
	EncryptionKey       string
	ExportsDir          string
	UploadsDir          string
	CORSOrigin          string
	EnableThreeWayRecon bool
}

func Load() Config {
	return Config{
		DatabaseURL:         getEnv("DATABASE_URL", "postgres://recon:recon@localhost:5433/recon?sslmode=disable"),
		Port:                getEnv("PORT", "8080"),
		EncryptionKey:       getEnv("ENCRYPTION_KEY", "change-me-to-32-byte-secret-key!!"),
		ExportsDir:          getEnv("EXPORTS_DIR", "./data/exports"),
		UploadsDir:          getEnv("UPLOADS_DIR", "./data/uploads"),
		CORSOrigin:          getEnv("CORS_ORIGIN", "http://localhost:5173"),
		EnableThreeWayRecon: getEnvBool("ENABLE_THREE_WAY_RECON", false),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func (c Config) PortInt() int {
	p, err := strconv.Atoi(c.Port)
	if err != nil {
		return 8080
	}
	return p
}
