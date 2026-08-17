package services

import (
	"context"
	"fmt"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type Importer struct {
	ocr        ports.OCREngine
	repository ports.NodeWarRepository
	timeout    time.Duration
	logger     ports.Logger
	archiver   ports.ParseFailureArchiver
}

var _ ports.ScoreboardImportUseCase = (*Importer)(nil)

func NewImporter(
	ocr ports.OCREngine,
	repository ports.NodeWarRepository,
	timeout time.Duration,
	logger ports.Logger,
	archiver ports.ParseFailureArchiver,
) *Importer {
	if logger == nil {
		logger = ports.NopLogger{}
	}
	if archiver == nil {
		archiver = ports.NopParseFailureArchiver{}
	}
	return &Importer{
		ocr:        ocr,
		repository: repository,
		timeout:    timeout,
		logger:     logger,
		archiver:   archiver,
	}
}

func (s *Importer) ImportScoreboard(
	ctx context.Context,
	ownerID string,
	jobID string,
	imagePath string,
	sourceFile string,
) (domain.ImportedNodeWar, error) {
	ocrContext, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	requestID := ports.RequestID(ctx)
	ocrStartedAt := time.Now()
	s.logger.Infow(
		"scoreboard OCR started",
		"request_id", requestID,
		"mode", "parse_and_save",
	)
	raw, err := s.ocr.ExtractScoreboard(ocrContext, imagePath)
	if err != nil {
		archiveParseFailure(ctx, s.archiver, s.logger, imagePath, "ocr", nil, err)
		s.logger.Errorw(
			"scoreboard OCR failed",
			"request_id", requestID,
			"mode", "parse_and_save",
			"duration_ms", time.Since(ocrStartedAt).Milliseconds(),
			"error", err,
		)
		return domain.ImportedNodeWar{}, err
	}
	s.logger.Infow(
		"scoreboard OCR completed",
		"request_id", requestID,
		"mode", "parse_and_save",
		"duration_ms", time.Since(ocrStartedAt).Milliseconds(),
		"result_bytes", len(raw),
	)

	normalizeStartedAt := time.Now()
	s.logger.Infow("scoreboard normalization started", "request_id", requestID)
	war, err := domain.NormalizeScoreboard(raw, sourceFile)
	if err != nil {
		archiveParseFailure(
			ctx,
			s.archiver,
			s.logger,
			imagePath,
			"normalization",
			raw,
			err,
		)
		s.logger.Errorw(
			"scoreboard normalization failed",
			"request_id", requestID,
			"duration_ms", time.Since(normalizeStartedAt).Milliseconds(),
			"error", err,
		)
		return domain.ImportedNodeWar{}, err
	}
	s.logger.Infow(
		"scoreboard normalization completed",
		"request_id", requestID,
		"duration_ms", time.Since(normalizeStartedAt).Milliseconds(),
		"player_count", len(war.Players),
		"needs_review", war.NeedsReview,
	)

	persistStartedAt := time.Now()
	s.logger.Infow(
		"scoreboard persistence started",
		"request_id", requestID,
		"player_count", len(war.Players),
	)
	id, err := s.repository.CompleteImport(ctx, ownerID, jobID, war)
	if err != nil {
		s.logger.Errorw(
			"scoreboard persistence failed",
			"request_id", requestID,
			"duration_ms", time.Since(persistStartedAt).Milliseconds(),
			"error", err,
		)
		return domain.ImportedNodeWar{}, fmt.Errorf("persist scoreboard: %w", err)
	}
	s.logger.Infow(
		"scoreboard persistence completed",
		"request_id", requestID,
		"duration_ms", time.Since(persistStartedAt).Milliseconds(),
		"node_war_id", id,
		"player_count", len(war.Players),
	)

	var date *string
	if war.WarDate != nil {
		formatted := war.WarDate.Format("2006-01-02")
		date = &formatted
	}
	return domain.ImportedNodeWar{
		ID:          id,
		WarDate:     date,
		Result:      war.Result,
		NeedsReview: war.NeedsReview,
		PlayerCount: len(war.Players),
	}, nil
}
