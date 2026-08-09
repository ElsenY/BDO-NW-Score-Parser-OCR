package services

import (
	"context"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type fixedOCREngine struct {
	result []byte
	calls  int
}

func (f *fixedOCREngine) ExtractScoreboard(
	_ context.Context,
	_ string,
) ([]byte, error) {
	f.calls++
	return f.result, nil
}

type recordingRepository struct {
	created *domain.NodeWar
	ownerID string
}

func (r *recordingRepository) Create(
	_ context.Context,
	ownerID string,
	war domain.NodeWar,
) (string, error) {
	r.ownerID = ownerID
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
	service := NewImporter(ocr, repository, time.Second, ports.NopLogger{})
	result, err := service.ImportScoreboard(
		context.Background(),
		"user-id",
		"/tmp/score.png",
		"score.png",
	)
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if result.ID != "war-id" || result.PlayerCount != 1 {
		t.Fatalf("result = %+v", result)
	}
	if repository.created == nil || repository.ownerID != "user-id" {
		t.Fatalf("repository owner = %q, war = %+v", repository.ownerID, repository.created)
	}
}
