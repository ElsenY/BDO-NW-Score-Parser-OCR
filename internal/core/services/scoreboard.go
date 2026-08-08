package services

import (
	"context"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
)

// Scoreboard coordinates the scoreboard parsing use case.
type Scoreboard struct {
	ocr     ports.OCREngine
	timeout time.Duration
}

var _ ports.ScoreboardUseCase = (*Scoreboard)(nil)

func NewScoreboard(ocr ports.OCREngine, timeout time.Duration) *Scoreboard {
	return &Scoreboard{ocr: ocr, timeout: timeout}
}

func (s *Scoreboard) ParseScoreboard(
	ctx context.Context,
	imagePath string,
) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	return s.ocr.ExtractScoreboard(ctx, imagePath)
}
