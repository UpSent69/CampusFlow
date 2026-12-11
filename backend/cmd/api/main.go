package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Quantum103/Hacss/backend/internal/adminextras"
	"github.com/Quantum103/Hacss/backend/internal/administration"
	"github.com/Quantum103/Hacss/backend/internal/auth"
	"github.com/Quantum103/Hacss/backend/internal/config"
	"github.com/Quantum103/Hacss/backend/internal/curator"
	"github.com/Quantum103/Hacss/backend/internal/database"
	"github.com/Quantum103/Hacss/backend/internal/demodata"
	"github.com/Quantum103/Hacss/backend/internal/events"
	"github.com/Quantum103/Hacss/backend/internal/httpserver"
	"github.com/Quantum103/Hacss/backend/internal/moderation"
	"github.com/Quantum103/Hacss/backend/internal/registrations"
	"github.com/Quantum103/Hacss/backend/internal/studentactivity"
	"github.com/Quantum103/Hacss/backend/internal/studentdetails"
	"github.com/Quantum103/Hacss/backend/internal/vkbot"
)

func main() {
	if err := run(); err != nil {
		slog.Error("backend stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := newLogger(cfg.Environment)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connectCtx, cancelConnect := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	pool, err := database.NewPool(connectCtx, cfg.Database)
	cancelConnect()
	if err != nil {
		return err
	}
	defer pool.Close()

	// Keep the real PostgreSQL demo environment populated for local evaluation.
	// This block is intentionally disabled for test and production environments.
	if cfg.Environment == "development" {
		seedCtx, cancelSeed := context.WithTimeout(ctx, 30*time.Second)
		seedErr := demodata.Seed(seedCtx, pool.Raw(), auth.Argon2idHasher{}, time.Now())
		cancelSeed()
		if seedErr != nil {
			return fmt.Errorf("initialize development demo data: %w", seedErr)
		}
		logger.Info("development demo data is ready",
			"demo_accounts", 7,
			"demo_groups", 2,
		)
	}

	authService, err := auth.NewService(auth.NewPostgresRepository(pool.Raw()), auth.Argon2idHasher{})
	if err != nil {
		return fmt.Errorf("initialize authentication service: %w", err)
	}
	authHandler := auth.NewHandler(authService, cfg.Security)

	adminExtrasHandler, err := adminextras.NewHandler(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize admin extras handler: %w", err)
	}

	eventRepository, err := events.NewPostgresRepository(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize events repository: %w", err)
	}
	eventService, err := events.NewService(eventRepository)
	if err != nil {
		return fmt.Errorf("initialize events service: %w", err)
	}
	eventHandler, err := events.NewHandler(eventService)
	if err != nil {
		return fmt.Errorf("initialize events handler: %w", err)
	}

	moderationRepository, err := moderation.NewPostgresRepository(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize moderation repository: %w", err)
	}
	moderationService, err := moderation.NewService(moderationRepository, eventService)
	if err != nil {
		return fmt.Errorf("initialize moderation service: %w", err)
	}
	moderationHandler, err := moderation.NewHandler(moderationService)
	if err != nil {
		return fmt.Errorf("initialize moderation handler: %w", err)
	}

	registrationRepository, err := registrations.NewPostgresRepository(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize registrations repository: %w", err)
	}
	registrationService, err := registrations.NewService(registrationRepository)
	if err != nil {
		return fmt.Errorf("initialize registrations service: %w", err)
	}
	registrationHandler, err := registrations.NewHandler(registrationService)
	if err != nil {
		return fmt.Errorf("initialize registrations handler: %w", err)
	}

	var vkBot *vkbot.Bot
	if cfg.VK.Token != "" {
		vkBot = vkbot.New(cfg.VK, eventService, logger, pool.Raw())
		registrationHandler.SetQRNotifier(vkBot)
	}

	administrationRepository, err := administration.NewPostgresRepository(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize administration repository: %w", err)
	}
	administrationService, err := administration.NewService(administrationRepository)
	if err != nil {
		return fmt.Errorf("initialize administration service: %w", err)
	}
	administrationHandler, err := administration.NewHandler(administrationService)
	if err != nil {
		return fmt.Errorf("initialize administration handler: %w", err)
	}

	curatorRepository, err := curator.NewPostgresRepository(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize curator repository: %w", err)
	}
	curatorHandler, err := curator.NewHandler(curatorRepository)
	if err != nil {
		return fmt.Errorf("initialize curator handler: %w", err)
	}

	studentDetailsHandler, err := studentdetails.NewHandler(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize student details handler: %w", err)
	}

	studentActivityRepository, err := studentactivity.NewPostgresRepository(pool.Raw())
	if err != nil {
		return fmt.Errorf("initialize student activity repository: %w", err)
	}
	studentActivityHandler, err := studentactivity.NewHandler(studentActivityRepository)
	if err != nil {
		return fmt.Errorf("initialize student activity handler: %w", err)
	}

	address := net.JoinHostPort(cfg.HTTP.Host, strconv.Itoa(cfg.HTTP.Port))
	var handler http.Handler = httpserver.NewRouter(logger, pool, cfg.Database.ConnectTimeout, httpserver.RouterOptions{
		DemoLogin:              cfg.Environment == "development",
		AllowedOrigins:         cfg.Security.AllowedOrigins,
		TrustedProxies:         cfg.Security.TrustedProxies,
		AuthHandler:            authHandler,
		EventsHandler:          eventHandler,
		ModerationHandler:      moderationHandler,
		RegistrationsHandler:   registrationHandler,
		AdministrationHandler:  administrationHandler,
		CuratorHandler:         curatorHandler,
		AdminExtrasHandler:     adminExtrasHandler,
		StudentDetailsHandler:  studentDetailsHandler,
		StudentActivityHandler: studentActivityHandler,
		VKHandler:              vkBot,
	})
	if frontendDir := os.Getenv("FRONTEND_DIR"); frontendDir != "" {
		handler, err = httpserver.WithFrontend(handler, os.DirFS(frontendDir))
		if err != nil {
			return fmt.Errorf("initialize frontend: %w", err)
		}
	}
	server := &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: cfg.HTTP.ReadTimeout,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
	}

	serverErrors := make(chan error, 1)
	if vkBot != nil {
		botCtx, cancelBot := context.WithCancel(ctx)
		defer cancelBot()
		go vkBot.Run(botCtx)
	}
	go func() {
		logger.Info("HTTP server started", "address", address, "environment", cfg.Environment)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return err
	}
	logger.Info("HTTP server stopped gracefully")
	return nil
}

func newLogger(environment string) *slog.Logger {
	if environment == "production" {
		return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
}
