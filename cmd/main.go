package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"bdo-node-war-score-parser/internal/adapters/inbound/httpapi"
	"bdo-node-war-score-parser/internal/adapters/outbound/postgres"
	"bdo-node-war-score-parser/internal/adapters/outbound/pythonocr"
	"bdo-node-war-score-parser/internal/adapters/outbound/supabaseauth"
	"bdo-node-war-score-parser/internal/config"
	"bdo-node-war-score-parser/internal/core/ports"
	"bdo-node-war-score-parser/internal/core/services"
	"github.com/joho/godotenv"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func main() {
	if err := loadEnvironment(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	baseLogger, err := newLogger()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "create logger: %v\n", err)
		os.Exit(1)
	}
	logger := baseLogger.Sugar()
	defer func() { _ = logger.Sync() }()

	if err := run(logger); err != nil {
		logger.Errorw("application stopped", "error", err)
		_ = logger.Sync()
		os.Exit(1)
	}
}

func run(logger ports.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	startupContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)

	repository, err := postgres.New(startupContext, cfg.DatabaseURL)
	cancel()
	if err != nil {
		return err
	}
	defer repository.Close()
	identityVerifier, err := supabaseauth.New(cfg.SupabaseURL, cfg.SupabaseAPIKey, nil)
	if err != nil {
		return err
	}

	ocrEngine := pythonocr.New(
		cfg.PythonBin,
		cfg.ScriptPath,
		cfg.ClassIconsPath,
		cfg.OCRConcurrency,
		logger,
	)
	parseScoreboard := services.NewScoreboard(ocrEngine, cfg.OCRTimeout, logger)
	importScoreboard := services.NewImporter(
		ocrEngine,
		repository,
		cfg.OCRTimeout,
		logger,
	)
	app := httpapi.NewWithPersistence(
		parseScoreboard,
		importScoreboard,
		identityVerifier,
		cfg.MaxUploadBytes,
		logger,
	)

	logger.Infow(
		"BDO Node War OCR API starting",
		"address", cfg.Address,
		"ocr_timeout", cfg.OCRTimeout,
		"ocr_concurrency", cfg.OCRConcurrency,
	)
	return app.Listen(cfg.Address)
}

func newLogger() (*zap.Logger, error) {
	loggerConfig := zap.NewProductionConfig()
	loggerConfig.EncoderConfig.TimeKey = "timestamp"
	loggerConfig.EncoderConfig.EncodeTime = zapcore.ISO8601TimeEncoder
	return loggerConfig.Build()
}

func loadEnvironment() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load .env: %w", err)
	}
	return nil
}
