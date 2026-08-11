package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
)

type blockingOCREngine struct{}

func (blockingOCREngine) ExtractScoreboard(
	ctx context.Context,
	_ string,
) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestScoreboardEnforcesTimeout(t *testing.T) {
	service := NewScoreboard(
		blockingOCREngine{},
		time.Millisecond,
		ports.NopLogger{},
		ports.NopParseFailureArchiver{},
	)

	_, err := service.ParseScoreboard(context.Background(), "scoreboard.png")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context deadline exceeded", err)
	}
}
