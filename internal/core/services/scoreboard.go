package services

import (
	"context"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
)

// Scoreboard coordinates the scoreboard parsing use case.
type Scoreboard struct {
	ocr      ports.OCREngine
	timeout  time.Duration
	logger   ports.Logger
	archiver ports.ParseFailureArchiver
}

var _ ports.ScoreboardUseCase = (*Scoreboard)(nil)

func NewScoreboard(
	ocr ports.OCREngine,
	timeout time.Duration,
	logger ports.Logger,
	archiver ports.ParseFailureArchiver,
) *Scoreboard {
	if logger == nil {
		logger = ports.NopLogger{}
	}
	if archiver == nil {
		archiver = ports.NopParseFailureArchiver{}
	}
	return &Scoreboard{
		ocr:      ocr,
		timeout:  timeout,
		logger:   logger,
		archiver: archiver,
	}
}

func (s *Scoreboard) ParseScoreboard(
	ctx context.Context,
	imagePath string,
) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	startedAt := time.Now()
	requestID := ports.RequestID(ctx)
	s.logger.Infow(
		"scoreboard OCR started",
		"request_id", requestID,
		"mode", "parse_only",
	)
	result, err := s.ocr.ExtractScoreboard(ctx, imagePath)
	if err != nil {
		archiveParseFailure(ctx, s.archiver, s.logger, imagePath, "ocr", nil, err)
		s.logger.Errorw(
			"scoreboard OCR failed",
			"request_id", requestID,
			"mode", "parse_only",
			"duration_ms", time.Since(startedAt).Milliseconds(),
			"error", err,
		)
		return nil, err
	}
	s.logger.Infow(
		"scoreboard OCR completed",
		"request_id", requestID,
		"mode", "parse_only",
		"duration_ms", time.Since(startedAt).Milliseconds(),
		"result_bytes", len(result),
	)
	return result, nil
}
