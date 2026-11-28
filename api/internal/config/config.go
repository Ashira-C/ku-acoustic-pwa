package config

import (
	"errors"
	"fmt"
	"io/fs"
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

	// Email. "log" prints emails to the log instead of sending (local dev only).
	MailProvider string `env:"MAIL_PROVIDER" envDefault:"log"`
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

	switch cfg.MailProvider {
	case "log":
		if cfg.IsProduction() {
			return Config{}, errors.New(`MAIL_PROVIDER="log" only prints emails; set a real provider in production`)
		}
	default:
		return Config{}, fmt.Errorf("unknown MAIL_PROVIDER %q", cfg.MailProvider)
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