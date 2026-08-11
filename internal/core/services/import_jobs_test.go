package services

import (
	"context"
	"fmt"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type controlledImporter struct {
	started   chan struct{}
	release   chan struct{}
	result    domain.ImportedNodeWar
	err       error
	requestID string
}

func (i *controlledImporter) ImportScoreboard(
	ctx context.Context,
	_ string,
	_ string,
	_ string,
) (domain.ImportedNodeWar, error) {
	i.requestID = ports.RequestID(ctx)
	close(i.started)
	<-i.release
	return i.result, i.err
}

func TestImportJobsRunsInBackgroundAndCleansUpload(t *testing.T) {
	importer := &controlledImporter{
		started: make(chan struct{}),
		release: make(chan struct{}),
		result: domain.ImportedNodeWar{
			ID:          "war-id",
			PlayerCount: 15,
		},
	}
	cleanupCalled := make(chan struct{})
	jobs := NewImportJobs(importer, time.Hour, ports.NopLogger{})
	job := jobs.Enqueue(
		"owner-id",
		"/tmp/score.png",
		"score.png",
		"request-id",
		func() { close(cleanupCalled) },
	)

	select {
	case <-importer.started:
	case <-time.After(time.Second):
		t.Fatal("background import did not start")
	}
	processing, ok := jobs.Get("owner-id", job.ID)
	if !ok || processing.Status != domain.ImportJobProcessing {
		t.Fatalf("processing job = %+v, found = %v", processing, ok)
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
	if importer.requestID != "request-id" {
		t.Fatalf("background request ID = %q", importer.requestID)
	}
	select {
	case <-cleanupCalled:
	case <-time.After(time.Second):
		t.Fatal("upload cleanup was not called")
	}
	if _, visible := jobs.Get("another-owner", job.ID); visible {
		t.Fatal("job was visible to a different owner")
	}
}

func TestImportJobsExposeSafeFailure(t *testing.T) {
	importer := &controlledImporter{
		started: make(chan struct{}),
		release: make(chan struct{}),
		err:     fmt.Errorf("details: %w", ports.ErrUnprocessableScoreboard),
	}
	jobs := NewImportJobs(importer, time.Hour, ports.NopLogger{})
	job := jobs.Enqueue("owner-id", "score.png", "score.png", "request-id", nil)
	<-importer.started
	close(importer.release)

	failed := waitForJobStatus(t, jobs, "owner-id", job.ID, domain.ImportJobFailed)
	if failed.Error == nil || failed.Error.Code != "unprocessable_scoreboard" {
		t.Fatalf("failed job = %+v", failed)
	}
	if failed.Error.Message !=
		"the uploaded image could not be parsed as a Node War scoreboard" {
		t.Fatalf("public error = %+v", failed.Error)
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
		job, ok := jobs.Get(ownerID, jobID)
		if ok && job.Status == want {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	job, _ := jobs.Get(ownerID, jobID)
	t.Fatalf("job status = %q, want %q", job.Status, want)
	return domain.ImportJob{}
}
