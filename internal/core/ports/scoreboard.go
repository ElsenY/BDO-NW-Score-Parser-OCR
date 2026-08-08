package ports

import (
	"context"
	"errors"
)

// ErrUnprocessableScoreboard indicates that an OCR engine ran successfully
// enough to inspect an image, but could not parse it as a Node War scoreboard.
var ErrUnprocessableScoreboard = errors.New("scoreboard could not be parsed")

// ScoreboardUseCase is the inbound port exposed by the application core.
type ScoreboardUseCase interface {
	ParseScoreboard(ctx context.Context, imagePath string) ([]byte, error)
}

// OCREngine is the outbound port required by the application core.
type OCREngine interface {
	ExtractScoreboard(ctx context.Context, imagePath string) ([]byte, error)
}
