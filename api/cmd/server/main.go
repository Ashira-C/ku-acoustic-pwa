package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/auth"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/availability"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/clip"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/config"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/db"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/event"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/health"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/notification"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/part"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/platform"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/ratelimit"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/room"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/schedule"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/server"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/signup"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/song"
	"github.com/Ashira-C/ku-acoustic-pwa/api/internal/user"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	logger := platform.NewLogger(cfg.IsProduction())
	slog.SetDefault(logger)

	// Cancelled on Ctrl+C (local) or SIGTERM (sent by Render/Docker on deploy/stop).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := platform.NewPostgresPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	rdb, err := platform.NewRedisClient(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	// Wiring: repository -> service -> handler.
	queries := db.New(pool)
	partHandler := part.NewHandler(part.NewService(part.NewRepository(queries)), logger)

	// Auth: Google proves who the member is (@ku.th); sessions are our own
	// (JWT access token + rotating refresh token stored in Postgres).
	accessTokens, err := auth.NewAccessTokens(cfg.JWTSecret, cfg.AccessTokenTTL)
	if err != nil {
		return err
	}
	authRepo := auth.NewRepository(pool, queries)
	sessions := auth.NewSessions(authRepo, authRepo, accessTokens, auth.SessionConfig{
		RefreshTTL: cfg.RefreshTokenTTL,
		ReuseGrace: 10 * time.Second,
	})
	google := auth.NewGoogleProvider(ctx, auth.GoogleConfig{
		ClientID:     cfg.GoogleClientID,
		ClientSecret: cfg.GoogleClientSecret,
		RedirectURL:  cfg.GoogleRedirectURL,
	})
	signIn := auth.NewSignIn(authRepo, sessions, ratelimit.New(rdb), cfg.JWTSecret, logger)
	authHandler := auth.NewHandler(google, signIn, sessions, auth.CookieConfig{Secure: cfg.CookieSecure}, logger)

	userHandler := user.NewHandler(user.NewService(user.NewRepository(pool, queries), sessions, logger), logger)
	eventService := event.NewService(event.NewRepository(pool, queries), logger)
	eventHandler := event.NewHandler(eventService, logger)
	signupHandler := signup.NewHandler(signup.NewService(signup.NewRepository(pool, queries), eventService, logger), logger)
	songService := song.NewService(song.NewRepository(pool, queries), eventService, logger)
	songHandler := song.NewHandler(songService, logger)
	clipHandler := clip.NewHandler(clip.NewService(clip.NewRepository(pool, queries), songService, logger), logger)
	availabilityHandler := availability.NewHandler(availability.NewService(availability.NewRepository(pool, queries), logger), logger)
	roomHandler := room.NewHandler(room.NewService(room.NewRepository(queries), logger), logger)
	scheduleHandler := schedule.NewHandler(
		schedule.NewService(schedule.NewRepository(pool, queries), eventService, logger), cfg.SchedulerKey, logger)
	if cfg.SchedulerKey == "" {
		logger.Warn("SCHEDULER_KEY is not set: the weekly schedule job endpoint is off")
	}

	notificationHandler := notification.NewHandler(notification.NewService(notification.NewRepository(queries)), logger)

	healthHandler := health.NewHandler(map[string]health.CheckFunc{
		"postgres": pool.Ping,
		"redis": func(ctx context.Context) error {
			return rdb.Ping(ctx).Err()
		},
	})

	router := server.NewRouter(server.Deps{
		Logger:  logger,
		Health:  healthHandler,
		Parts:   partHandler,
		Auth:    authHandler,
		Users:   userHandler,
		Events:  eventHandler,
		Signups: signupHandler,
		Songs:   songHandler,
		Clips:   clipHandler,

		Availability:  availabilityHandler,
		Rooms:         roomHandler,
		Schedule:      scheduleHandler,
		Notifications: notificationHandler,

		RequireAuth: auth.RequireAuth(accessTokens),
	})

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("starting API", "env", cfg.AppEnv, "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining requests")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	logger.Info("server stopped")
	return nil
}
