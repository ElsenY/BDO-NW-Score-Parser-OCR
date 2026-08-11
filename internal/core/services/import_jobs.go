package services

import (
	"context"
	"errors"
	"sync"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/google/uuid"
)

const defaultImportJobRetention = 24 * time.Hour

type importJobEntry struct {
	ownerID string
	job     domain.ImportJob
}

type ImportJobs struct {
	importer  ports.ScoreboardImportUseCase
	retention time.Duration
	logger    ports.Logger
	mu        sync.Mutex
	jobs      map[string]importJobEntry
}

var _ ports.ScoreboardImportJobUseCase = (*ImportJobs)(nil)

func NewImportJobs(
	importer ports.ScoreboardImportUseCase,
	retention time.Duration,
	logger ports.Logger,
) *ImportJobs {
	if retention <= 0 {
		retention = defaultImportJobRetention
	}
	if logger == nil {
		logger = ports.NopLogger{}
	}
	return &ImportJobs{
		importer:  importer,
		retention: retention,
		logger:    logger,
		jobs:      make(map[string]importJobEntry),
	}
}

func (s *ImportJobs) Enqueue(
	ownerID string,
	imagePath string,
	sourceFile string,
	requestID string,
	cleanup func(),
) domain.ImportJob {
	if cleanup == nil {
		cleanup = func() {}
	}
	now := time.Now().UTC()
	job := domain.ImportJob{
		ID:          uuid.NewString(),
		Status:      domain.ImportJobQueued,
		SubmittedAt: now,
	}

	s.mu.Lock()
	s.pruneLocked(now)
	s.jobs[job.ID] = importJobEntry{ownerID: ownerID, job: job}
	s.mu.Unlock()

	s.logger.Infow(
		"scoreboard import queued",
		"request_id", requestID,
		"job_id", job.ID,
	)
	go s.run(job.ID, ownerID, imagePath, sourceFile, requestID, cleanup)
	return job
}

func (s *ImportJobs) Get(ownerID string, jobID string) (domain.ImportJob, bool) {
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	entry, ok := s.jobs[jobID]
	if !ok || entry.ownerID != ownerID {
		return domain.ImportJob{}, false
	}
	return entry.job, true
}

func (s *ImportJobs) run(
	jobID string,
	ownerID string,
	imagePath string,
	sourceFile string,
	requestID string,
	cleanup func(),
) {
	defer cleanup()
	startedAt := time.Now().UTC()
	s.update(jobID, func(job *domain.ImportJob) {
		job.Status = domain.ImportJobProcessing
		job.StartedAt = &startedAt
	})
	s.logger.Infow(
		"background scoreboard import started",
		"request_id", requestID,
		"job_id", jobID,
	)

	ctx := ports.WithRequestID(context.Background(), requestID)
	result, err := s.importer.ImportScoreboard(ctx, ownerID, imagePath, sourceFile)
	finishedAt := time.Now().UTC()
	if err != nil {
		failure := publicImportFailure(err)
		s.update(jobID, func(job *domain.ImportJob) {
			job.Status = domain.ImportJobFailed
			job.FinishedAt = &finishedAt
			job.Error = &failure
		})
		s.logger.Errorw(
			"background scoreboard import failed",
			"request_id", requestID,
			"job_id", jobID,
			"duration_ms", time.Since(startedAt).Milliseconds(),
			"error", err,
		)
		return
	}

	s.update(jobID, func(job *domain.ImportJob) {
		job.Status = domain.ImportJobCompleted
		job.FinishedAt = &finishedAt
		job.Result = &result
	})
	s.logger.Infow(
		"background scoreboard import completed",
		"request_id", requestID,
		"job_id", jobID,
		"node_war_id", result.ID,
		"duration_ms", time.Since(startedAt).Milliseconds(),
	)
}

func (s *ImportJobs) update(jobID string, update func(*domain.ImportJob)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.jobs[jobID]
	if !ok {
		return
	}
	update(&entry.job)
	s.jobs[jobID] = entry
}

func (s *ImportJobs) pruneLocked(now time.Time) {
	for jobID, entry := range s.jobs {
		if entry.job.FinishedAt == nil {
			continue
		}
		if now.Sub(*entry.job.FinishedAt) >= s.retention {
			delete(s.jobs, jobID)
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
