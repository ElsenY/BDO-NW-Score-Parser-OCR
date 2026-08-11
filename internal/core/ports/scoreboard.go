package ports

import (
	"context"
	"errors"

	"bdo-node-war-score-parser/internal/core/domain"
)

// ErrUnprocessableScoreboard indicates that an OCR engine ran successfully
// enough to inspect an image, but could not parse it as a Node War scoreboard.
var ErrUnprocessableScoreboard = errors.New("scoreboard could not be parsed")

var ErrUnauthenticated = errors.New("authentication failed")

var ErrNodeWarNotFound = errors.New("node war not found")

// ScoreboardUseCase is the inbound port exposed by the application core.
type ScoreboardUseCase interface {
	ParseScoreboard(ctx context.Context, imagePath string) ([]byte, error)
}

// OCREngine is the outbound port required by the application core.
type OCREngine interface {
	ExtractScoreboard(ctx context.Context, imagePath string) ([]byte, error)
}

type ScoreboardImportUseCase interface {
	ImportScoreboard(
		ctx context.Context,
		ownerID string,
		imagePath string,
		sourceFile string,
	) (domain.ImportedNodeWar, error)
}

type ScoreboardImportJobUseCase interface {
	Enqueue(
		ownerID string,
		imagePath string,
		sourceFile string,
		requestID string,
		cleanup func(),
	) domain.ImportJob
	Get(ownerID string, jobID string) (domain.ImportJob, bool)
}

type NodeWarReadUseCase interface {
	ListNodeWars(
		ctx context.Context,
		ownerID string,
	) (domain.NodeWarList, error)
	GetNodeWarScores(
		ctx context.Context,
		ownerID string,
		nodeWarID string,
	) (domain.NodeWarScores, error)
}

type NodeWarRepository interface {
	Create(ctx context.Context, ownerID string, war domain.NodeWar) (string, error)
}

type NodeWarReadRepository interface {
	ListByOwner(
		ctx context.Context,
		ownerID string,
	) (domain.NodeWarList, error)
	GetByID(
		ctx context.Context,
		ownerID string,
		nodeWarID string,
	) (domain.NodeWarScores, error)
}

type IdentityVerifier interface {
	VerifyAccessToken(ctx context.Context, accessToken string) (string, error)
}
