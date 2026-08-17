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
	ID               string            `json:"job_id"`
	OriginalFilename string            `json:"original_filename"`
	Status           ImportJobStatus   `json:"status"`
	SubmittedAt      time.Time         `json:"submitted_at"`
	StartedAt        *time.Time        `json:"started_at,omitempty"`
	FinishedAt       *time.Time        `json:"finished_at,omitempty"`
	UpdatedAt        time.Time         `json:"updated_at"`
	Result           *ImportedNodeWar  `json:"result,omitempty"`
	Error            *ImportJobFailure `json:"error,omitempty"`
}

type ImportJobList struct {
	Jobs  []ImportJob `json:"jobs"`
	Count int         `json:"count"`
}

type ImportJobFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
