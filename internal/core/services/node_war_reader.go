package services

import (
	"context"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type NodeWarReader struct {
	repository ports.NodeWarReadRepository
}

var _ ports.NodeWarReadUseCase = (*NodeWarReader)(nil)

func NewNodeWarReader(repository ports.NodeWarReadRepository) *NodeWarReader {
	return &NodeWarReader{repository: repository}
}

func (s *NodeWarReader) ListNodeWars(
	ctx context.Context,
	ownerID string,
) (domain.NodeWarList, error) {
	return s.repository.ListByOwner(ctx, ownerID)
}

func (s *NodeWarReader) GetNodeWarScores(
	ctx context.Context,
	ownerID string,
	nodeWarID string,
) (domain.NodeWarScores, error) {
	return s.repository.GetByID(ctx, ownerID, nodeWarID)
}
