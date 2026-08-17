package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type ImportJobs struct {
	importer   ports.ScoreboardImportUseCase
	repository ports.ImportJobRepository
	logger     ports.Logger
}

var _ ports.ScoreboardImportJobUseCase = (*ImportJobs)(nil)

func NewImportJobs(
	importer ports.ScoreboardImportUseCase,
	repository ports.ImportJobRepository,
	logger ports.Logger,
) *ImportJobs {
	if logger == nil {
		logger = ports.NopLogger{}
	}
	return &ImportJobs{
		importer:   importer,
		repository: repository,
		logger:     logger,
	}
}

func (s *ImportJobs) Enqueue(
	ctx context.Context,
	ownerID string,
	uploads []ports.ImportJobUpload,
) ([]domain.ImportJob, error) {
	if len(uploads) == 0 {
		return nil, errors.New("at least one upload is required")
	}
	originalFilenames := make([]string, len(uploads))
	for index := range uploads {
		originalFilenames[index] = uploads[index].OriginalFilename
	}
	jobs, err := s.repository.CreateImportJobs(ctx, ownerID, originalFilenames)
	if err != nil {
		cleanupImportUploads(uploads)
		return nil, fmt.Errorf("create import jobs: %w", err)
	}
	if len(jobs) != len(uploads) {
		cleanupImportUploads(uploads)
		return nil, fmt.Errorf(
			"created %d import jobs for %d uploads",
			len(jobs),
			len(uploads),
		)
	}

	for index := range jobs {
		job := jobs[index]
		upload := uploads[index]
		s.logger.Infow(
			"scoreboard import queued",
			"request_id", upload.RequestID,
			"job_id", job.ID,
			"original_filename", upload.OriginalFilename,
		)
		go s.run(job.ID, ownerID, upload)
	}
	return jobs, nil
}

func (s *ImportJobs) Get(
	ctx context.Context,
	ownerID string,
	jobID string,
) (domain.ImportJob, error) {
	return s.repository.GetImportJob(ctx, ownerID, jobID)
}

func (s *ImportJobs) List(
	ctx context.Context,
	ownerID string,
	limit int,
) (domain.ImportJobList, error) {
	return s.repository.ListImportJobs(ctx, ownerID, limit)
}

func (s *ImportJobs) run(
	jobID string,
	ownerID string,
	upload ports.ImportJobUpload,
) {
	if upload.Cleanup != nil {
		defer upload.Cleanup()
	}
	ctx := ports.WithRequestID(context.Background(), upload.RequestID)
	if err := s.repository.MarkImportJobProcessing(ctx, ownerID, jobID); err != nil {
		s.logger.Errorw(
			"background scoreboard import could not start",
			"request_id", upload.RequestID,
			"job_id", jobID,
			"error", err,
		)
		return
	}

	startedAt := time.Now().UTC()
	s.logger.Infow(
		"background scoreboard import started",
		"request_id", upload.RequestID,
		"job_id", jobID,
	)

	result, err := s.importer.ImportScoreboard(
		ctx,
		ownerID,
		jobID,
		upload.ImagePath,
		upload.OriginalFilename,
	)
	if err != nil {
		failure := publicImportFailure(err)
		statusErr := s.repository.MarkImportJobFailed(
			ctx,
			ownerID,
			jobID,
			failure,
		)
		s.logger.Errorw(
			"background scoreboard import failed",
			"request_id", upload.RequestID,
			"job_id", jobID,
			"duration_ms", time.Since(startedAt).Milliseconds(),
			"error", err,
			"status_update_error", statusErr,
		)
		return
	}

	s.logger.Infow(
		"background scoreboard import completed",
		"request_id", upload.RequestID,
		"job_id", jobID,
		"node_war_id", result.ID,
		"duration_ms", time.Since(startedAt).Milliseconds(),
	)
}

func cleanupImportUploads(uploads []ports.ImportJobUpload) {
	for index := range uploads {
		if uploads[index].Cleanup != nil {
			uploads[index].Cleanup()
		}
	}
}

func publicImportFailure(err error) domain.ImportJobFailure {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return domain.ImportJobFailure{
			Code:    "ocr_timeout",
			Message: "scoreboard OCR timed out",
		}
	case errors.Is(err, ports.ErrUnprocessableScoreboard):
		return domain.ImportJobFailure{
			Code:    "unprocessable_scoreboard",
			Message: "the uploaded image could not be parsed as a Node War scoreboard",
		}
	case errors.Is(err, domain.ErrInvalidOCRResult):
		return domain.ImportJobFailure{
			Code:    "invalid_ocr_result",
			Message: "the parsed scoreboard contains invalid values",
		}
	default:
		return domain.ImportJobFailure{
			Code:    "import_failed",
			Message: "could not save the parsed scoreboard",
		}
	}
}
