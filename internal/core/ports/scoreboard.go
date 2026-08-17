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

var ErrImportJobNotFound = errors.New("import job not found")

var ErrImportJobStateConflict = errors.New("import job state conflict")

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
		jobID string,
		imagePath string,
		sourceFile string,
	) (domain.ImportedNodeWar, error)
}

type ImportJobUpload struct {
	ImagePath        string
	OriginalFilename string
	RequestID        string
	Cleanup          func()
}

type ScoreboardImportJobUseCase interface {
	Enqueue(
		ctx context.Context,
		ownerID string,
		uploads []ImportJobUpload,
	) ([]domain.ImportJob, error)
	Get(
		ctx context.Context,
		ownerID string,
		jobID string,
	) (domain.ImportJob, error)
	List(
		ctx context.Context,
		ownerID string,
		limit int,
	) (domain.ImportJobList, error)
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
	CompleteImport(
		ctx context.Context,
		ownerID string,
		jobID string,
		war domain.NodeWar,
	) (string, error)
}

type ImportJobRepository interface {
	CreateImportJobs(
		ctx context.Context,
		ownerID string,
		originalFilenames []string,
	) ([]domain.ImportJob, error)
	MarkImportJobProcessing(
		ctx context.Context,
		ownerID string,
		jobID string,
	) error
	MarkImportJobFailed(
		ctx context.Context,
		ownerID string,
		jobID string,
		failure domain.ImportJobFailure,
	) error
	GetImportJob(
		ctx context.Context,
		ownerID string,
		jobID string,
	) (domain.ImportJob, error)
	ListImportJobs(
		ctx context.Context,
		ownerID string,
		limit int,
	) (domain.ImportJobList, error)
	FailInterruptedImportJobs(ctx context.Context) (int64, error)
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
