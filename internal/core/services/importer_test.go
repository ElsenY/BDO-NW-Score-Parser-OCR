package services

import (
	"bytes"
	"context"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type fixedOCREngine struct {
	result []byte
	err    error
	calls  int
}

func (f *fixedOCREngine) ExtractScoreboard(
	_ context.Context,
	_ string,
) ([]byte, error) {
	f.calls++
	return f.result, f.err
}

type recordingFailureArchiver struct {
	stage string
	data  []byte
	cause error
	calls int
}

func (a *recordingFailureArchiver) ArchiveParseFailure(
	_ context.Context,
	_ string,
	stage string,
	data []byte,
	cause error,
) (string, error) {
	a.calls++
	a.stage = stage
	a.data = append([]byte(nil), data...)
	a.cause = cause
	return "/failed/test", nil
}

type recordingRepository struct {
	created *domain.NodeWar
	ownerID string
	jobID   string
}

func (r *recordingRepository) CompleteImport(
	_ context.Context,
	ownerID string,
	jobID string,
	war domain.NodeWar,
) (string, error) {
	r.ownerID = ownerID
	r.jobID = jobID
	r.created = &war
	return "war-id", nil
}

func TestImporterNormalizesAndPersistsScoreboard(t *testing.T) {
	ocr := &fixedOCREngine{result: []byte(`{
		"date":"2026-08-09",
		"result":"WIN",
		"rows":[{"family_name":"APlayer","enemy_kill":"10"}]
	}`)}
	repository := &recordingRepository{}
	service := NewImporter(
		ocr,
		repository,
		time.Second,
		ports.NopLogger{},
		ports.NopParseFailureArchiver{},
	)
	result, err := service.ImportScoreboard(
		context.Background(),
		"user-id",
		"job-id",
		"/tmp/score.png",
		"score.png",
	)
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if result.ID != "war-id" || result.PlayerCount != 1 {
		t.Fatalf("result = %+v", result)
	}
	if repository.created == nil || repository.ownerID != "user-id" ||
		repository.jobID != "job-id" {
		t.Fatalf(
			"repository owner = %q, job = %q, war = %+v",
			repository.ownerID,
			repository.jobID,
			repository.created,
		)
	}
}

func TestImporterArchivesRawOCRDataWhenNormalizationFails(t *testing.T) {
	raw := []byte(`{"date":"2026-08-10","result":"WIN","rows":[]}`)
	ocr := &fixedOCREngine{result: raw}
	repository := &recordingRepository{}
	archiver := &recordingFailureArchiver{}
	service := NewImporter(
		ocr,
		repository,
		time.Second,
		ports.NopLogger{},
		archiver,
	)

	_, err := service.ImportScoreboard(
		context.Background(),
		"user-id",
		"job-id",
		"/tmp/score.png",
		"score.png",
	)
	if err == nil {
		t.Fatal("expected normalization error")
	}
	if archiver.calls != 1 || archiver.stage != "normalization" {
		t.Fatalf("archive calls = %d, stage = %q", archiver.calls, archiver.stage)
	}
	if !bytes.Equal(archiver.data, raw) {
		t.Fatalf("archived data = %s, want %s", archiver.data, raw)
	}
	if repository.created != nil {
		t.Fatal("repository was called after normalization failure")
	}
}
