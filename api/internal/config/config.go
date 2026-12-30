package config

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

// Config holds every setting the API reads from the environment.
type Config struct {
	AppEnv      string `env:"APP_ENV" envDefault:"development"`
	HTTPAddr    string `env:"HTTP_ADDR"`
	Port        string `env:"PORT"` // injected by Render in production
	DatabaseURL string `env:"DATABASE_URL,required,notEmpty"`
	RedisURL    string `env:"REDIS_URL,required,notEmpty"`

	// Auth
	JWTSecret       string        `env:"JWT_SECRET,required,notEmpty"`
	AccessTokenTTL  time.Duration `env:"ACCESS_TOKEN_TTL" envDefault:"15m"`
	RefreshTokenTTL time.Duration `env:"REFRESH_TOKEN_TTL" envDefault:"336h"` // 14 days
	// Secure flag on the refresh cookie. Defaults to true so production can never
	// forget it; set false only for plain-http local development.
	CookieSecure bool `env:"COOKIE_SECURE" envDefault:"true"`

	// Google sign-in (OAuth client from Google Cloud Console).
	GoogleClientID     string `env:"GOOGLE_CLIENT_ID,required,notEmpty"`
	GoogleClientSecret string `env:"GOOGLE_CLIENT_SECRET,required,notEmpty"`
	// Must be on the frontend origin so the callback goes through the Next.js
	// rewrite, e.g. http://localhost:3000/api/v1/auth/google/callback in dev.
	GoogleRedirectURL string `env:"GOOGLE_REDIRECT_URL,required,notEmpty"`

	// Shared secret of the scheduled job that makes the weekly rehearsal
	// schedule (GitHub Actions sends it in X-Scheduler-Key). Optional: when
	// empty the job endpoint is not mounted.
	SchedulerKey string `env:"SCHEDULER_KEY"`
}

// minJWTSecretBytes: an HS256 key should be at least as long as its 256-bit output.
const minJWTSecretBytes = 32

// Load reads an optional .env file, then parses environment variables into Config.
func Load() (Config, error) {
	// .env exists only for native local dev, so a missing file is fine.
	// godotenv never overrides variables that are already set,
	// so values from Docker or Render always win over the file.
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("parse env: %w", err)
	}

	if len(cfg.JWTSecret) < minJWTSecretBytes {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least %d bytes", minJWTSecretBytes)
	}

	if cfg.SchedulerKey != "" && len(cfg.SchedulerKey) < minJWTSecretBytes {
		return Config{}, fmt.Errorf("SCHEDULER_KEY must be at least %d bytes", minJWTSecretBytes)
	}

	if !strings.HasSuffix(cfg.GoogleRedirectURL, "/api/v1/auth/google/callback") {
		return Config{}, errors.New("GOOGLE_REDIRECT_URL must end with /api/v1/auth/google/callback")
	}
	if cfg.IsProduction() && !strings.HasPrefix(cfg.GoogleRedirectURL, "https://") {
		return Config{}, errors.New("GOOGLE_REDIRECT_URL must use https in production")
	}

	if cfg.HTTPAddr == "" {
		if cfg.Port != "" {
			cfg.HTTPAddr = ":" + cfg.Port
		} else {
			cfg.HTTPAddr = "localhost:8080"
		}
	}

	return cfg, nil
}

func (c Config) IsProduction() bool {
	return c.AppEnv == "production"
}