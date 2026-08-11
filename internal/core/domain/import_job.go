package domain

import "time"

type ImportJobStatus string

const (
	ImportJobQueued     ImportJobStatus = "queued"
	ImportJobProcessing ImportJobStatus = "processing"
	ImportJobCompleted  ImportJobStatus = "completed"
	ImportJobFailed     ImportJobStatus = "failed"
)

type ImportJob struct {
	ID          string            `json:"job_id"`
	Status      ImportJobStatus   `json:"status"`
	SubmittedAt time.Time         `json:"submitted_at"`
	StartedAt   *time.Time        `json:"started_at,omitempty"`
	FinishedAt  *time.Time        `json:"finished_at,omitempty"`
	Result      *ImportedNodeWar  `json:"result,omitempty"`
	Error       *ImportJobFailure `json:"error,omitempty"`
}

type ImportJobFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
