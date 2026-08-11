package services

import (
	"context"

	"bdo-node-war-score-parser/internal/core/ports"
)

func archiveParseFailure(
	ctx context.Context,
	archiver ports.ParseFailureArchiver,
	logger ports.Logger,
	imagePath string,
	stage string,
	data []byte,
	cause error,
) {
	archivePath, err := archiver.ArchiveParseFailure(
		ctx,
		imagePath,
		stage,
		data,
		cause,
	)
	if err != nil {
		logger.Errorw(
			"failed to archive parsing failure",
			"request_id", ports.RequestID(ctx),
			"stage", stage,
			"error", err,
		)
		return
	}
	if archivePath != "" {
		logger.Warnw(
			"parsing failure artifacts archived",
			"request_id", ports.RequestID(ctx),
			"stage", stage,
			"failed_output_path", archivePath,
		)
	}
}
