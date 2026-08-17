package services

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type controlledImporter struct {
	started   chan struct{}
	startOnce sync.Once
	release   chan struct{}
	result    domain.ImportedNodeWar
	err       error
	requestID string
	jobID     string
	source    string
	onSuccess func(string, domain.ImportedNodeWar)
}

func (i *controlledImporter) ImportScoreboard(
	ctx context.Context,
	_ string,
	jobID string,
	_ string,
	sourceFile string,
) (domain.ImportedNodeWar, error) {
	i.requestID = ports.RequestID(ctx)
	i.jobID = jobID
	i.source = sourceFile
	i.startOnce.Do(func() { close(i.started) })
	<-i.release
	if i.err == nil && i.onSuccess != nil {
		i.onSuccess(jobID, i.result)
	}
	return i.result, i.err
}

type memoryImportJobRepository struct {
	mu        sync.Mutex
	jobs      map[string]domain.ImportJob
	created   []string
	createErr error
}

func newMemoryImportJobRepository() *memoryImportJobRepository {
	return &memoryImportJobRepository{jobs: make(map[string]domain.ImportJob)}
}

func (r *memoryImportJobRepository) CreateImportJobs(
	_ context.Context,
	_ string,
	filenames []string,
) ([]domain.ImportJob, error) {
	if r.createErr != nil {
		return nil, r.createErr
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	jobs := make([]domain.ImportJob, len(filenames))
	for index, filename := range filenames {
		job := domain.ImportJob{
			ID:               fmt.Sprintf("job-%d", index+1),
			OriginalFilename: filename,
			Status:           domain.ImportJobQueued,
			SubmittedAt:      now,
			UpdatedAt:        now,
		}
		r.jobs[job.ID] = job
		jobs[index] = job
	}
	r.created = append([]string(nil), filenames...)
	return jobs, nil
}

func (r *memoryImportJobRepository) MarkImportJobProcessing(
	_ context.Context,
	_ string,
	jobID string,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	job := r.jobs[jobID]
	now := time.Now().UTC()
	job.Status = domain.ImportJobProcessing
	job.StartedAt = &now
	job.UpdatedAt = now
	r.jobs[jobID] = job
	return nil
}

func (r *memoryImportJobRepository) MarkImportJobFailed(
	_ context.Context,
	_ string,
	jobID string,
	failure domain.ImportJobFailure,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	job := r.jobs[jobID]
	now := time.Now().UTC()
	job.Status = domain.ImportJobFailed
	job.FinishedAt = &now
	job.UpdatedAt = now
	job.Error = &failure
	r.jobs[jobID] = job
	return nil
}

func (r *memoryImportJobRepository) GetImportJob(
	_ context.Context,
	_ string,
	jobID string,
) (domain.ImportJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	job, ok := r.jobs[jobID]
	if !ok {
		return domain.ImportJob{}, ports.ErrImportJobNotFound
	}
	return job, nil
}

func (r *memoryImportJobRepository) ListImportJobs(
	_ context.Context,
	_ string,
	_ int,
) (domain.ImportJobList, error) {
	return domain.ImportJobList{}, nil
}

func (r *memoryImportJobRepository) FailInterruptedImportJobs(
	_ context.Context,
) (int64, error) {
	return 0, nil
}

func (r *memoryImportJobRepository) complete(
	jobID string,
	result domain.ImportedNodeWar,
) {
	r.mu.Lock()
	defer r.mu.Unlock()
	job := r.jobs[jobID]
	now := time.Now().UTC()
	job.Status = domain.ImportJobCompleted
	job.FinishedAt = &now
	job.UpdatedAt = now
	job.Result = &result
	r.jobs[jobID] = job
}

func TestImportJobsRunInBackgroundAndCleanUpload(t *testing.T) {
	repository := newMemoryImportJobRepository()
	importer := &controlledImporter{
		started: make(chan struct{}),
		release: make(chan struct{}),
		result: domain.ImportedNodeWar{
			ID:          "war-id",
			PlayerCount: 15,
		},
		onSuccess: repository.complete,
	}
	cleanupCalled := make(chan struct{})
	jobs := NewImportJobs(importer, repository, ports.NopLogger{})
	created, err := jobs.Enqueue(
		context.Background(),
		"owner-id",
		[]ports.ImportJobUpload{{
			ImagePath:        "/tmp/score.png",
			OriginalFilename: "original score.png",
			RequestID:        "request-id",
			Cleanup:          func() { close(cleanupCalled) },
		}},
	)
	if err != nil {
		t.Fatalf("enqueue failed: %v", err)
	}
	job := created[0]

	select {
	case <-importer.started:
	case <-time.After(time.Second):
		t.Fatal("background import did not start")
	}
	processing, err := jobs.Get(context.Background(), "owner-id", job.ID)
	if err != nil || processing.Status != domain.ImportJobProcessing {
		t.Fatalf("processing job = %+v, error = %v", processing, err)
	}
	select {
	case <-cleanupCalled:
		t.Fatal("upload was cleaned before import completed")
	default:
	}

	close(importer.release)
	completed := waitForJobStatus(t, jobs, "owner-id", job.ID, domain.ImportJobCompleted)
	if completed.Result == nil || completed.Result.ID != "war-id" {
		t.Fatalf("completed job = %+v", completed)
	}
	if importer.requestID != "request-id" || importer.jobID != job.ID ||
		importer.source != "original score.png" {
		t.Fatalf(
			"request = %q, job = %q, source = %q",
			importer.requestID,
			importer.jobID,
			importer.source,
		)
	}
	select {
	case <-cleanupCalled:
	case <-time.After(time.Second):
		t.Fatal("upload cleanup was not called")
	}
}

func TestImportJobsCreateBatchBeforeWorkersStart(t *testing.T) {
	repository := newMemoryImportJobRepository()
	firstStarted := make(chan struct{})
	firstRelease := make(chan struct{})
	importer := &controlledImporter{
		started:   firstStarted,
		release:   firstRelease,
		result:    domain.ImportedNodeWar{ID: "war-id"},
		onSuccess: repository.complete,
	}
	jobs := NewImportJobs(importer, repository, ports.NopLogger{})
	created, err := jobs.Enqueue(
		context.Background(),
		"owner-id",
		[]ports.ImportJobUpload{
			{ImagePath: "first-path", OriginalFilename: "first.png"},
			{ImagePath: "second-path", OriginalFilename: "second.png"},
		},
	)
	if err != nil {
		t.Fatalf("enqueue failed: %v", err)
	}
	if len(created) != 2 || len(repository.created) != 2 ||
		repository.created[0] != "first.png" || repository.created[1] != "second.png" {
		t.Fatalf("created jobs = %+v, filenames = %v", created, repository.created)
	}
	close(firstRelease)
}

func TestImportJobsExposeSafeFailure(t *testing.T) {
	repository := newMemoryImportJobRepository()
	importer := &controlledImporter{
		started: make(chan struct{}),
		release: make(chan struct{}),
		err:     fmt.Errorf("details: %w", ports.ErrUnprocessableScoreboard),
	}
	jobs := NewImportJobs(importer, repository, ports.NopLogger{})
	created, err := jobs.Enqueue(
		context.Background(),
		"owner-id",
		[]ports.ImportJobUpload{{OriginalFilename: "score.png"}},
	)
	if err != nil {
		t.Fatalf("enqueue failed: %v", err)
	}
	<-importer.started
	close(importer.release)

	failed := waitForJobStatus(
		t,
		jobs,
		"owner-id",
		created[0].ID,
		domain.ImportJobFailed,
	)
	if failed.Error == nil || failed.Error.Code != "unprocessable_scoreboard" {
		t.Fatalf("failed job = %+v", failed)
	}
	if failed.Error.Message !=
		"the uploaded image could not be parsed as a Node War scoreboard" {
		t.Fatalf("public error = %+v", failed.Error)
	}
}

func TestImportJobsCleanEveryUploadWhenBatchCreationFails(t *testing.T) {
	repository := newMemoryImportJobRepository()
	repository.createErr = errors.New("database unavailable")
	jobs := NewImportJobs(&controlledImporter{}, repository, ports.NopLogger{})
	cleanupCalls := 0
	_, err := jobs.Enqueue(
		context.Background(),
		"owner-id",
		[]ports.ImportJobUpload{
			{OriginalFilename: "first.png", Cleanup: func() { cleanupCalls++ }},
			{OriginalFilename: "second.png", Cleanup: func() { cleanupCalls++ }},
		},
	)
	if err == nil {
		t.Fatal("expected enqueue error")
	}
	if cleanupCalls != 2 {
		t.Fatalf("cleanup calls = %d, want 2", cleanupCalls)
	}
}

func waitForJobStatus(
	t *testing.T,
	jobs *ImportJobs,
	ownerID string,
	jobID string,
	want domain.ImportJobStatus,
) domain.ImportJob {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		job, err := jobs.Get(context.Background(), ownerID, jobID)
		if err == nil && job.Status == want {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	job, _ := jobs.Get(context.Background(), ownerID, jobID)
	t.Fatalf("job status = %q, want %q", job.Status, want)
	return domain.ImportJob{}
}
