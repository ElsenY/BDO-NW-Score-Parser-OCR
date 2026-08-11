package pythonocr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
)

// Runner adapts the Python OCR script to the core OCREngine port.
type Runner struct {
	pythonBin              string
	scriptPath             string
	classIconsPath         string
	language               string
	cellRecognitionModel   string
	familyRecognitionModel string
	slots                  chan struct{}
	logger                 ports.Logger
}

var _ ports.OCREngine = (*Runner)(nil)

type processError struct {
	err    error
	output string
}

func (e *processError) Error() string {
	if e.output == "" {
		return fmt.Sprintf("OCR process failed: %v", e.err)
	}
	return fmt.Sprintf("OCR process failed: %v\n%s", e.err, e.output)
}

func (e *processError) Unwrap() error {
	return e.err
}

func New(
	pythonBin string,
	scriptPath string,
	classIconsPath string,
	language string,
	cellRecognitionModel string,
	familyRecognitionModel string,
	concurrency int,
	logger ports.Logger,
) *Runner {
	if logger == nil {
		logger = ports.NopLogger{}
	}
	return &Runner{
		pythonBin:              pythonBin,
		scriptPath:             scriptPath,
		classIconsPath:         classIconsPath,
		language:               language,
		cellRecognitionModel:   cellRecognitionModel,
		familyRecognitionModel: familyRecognitionModel,
		slots:                  make(chan struct{}, concurrency),
		logger:                 logger,
	}
}

func (r *Runner) ExtractScoreboard(
	ctx context.Context,
	imagePath string,
) ([]byte, error) {
	requestID := ports.RequestID(ctx)
	waitStartedAt := time.Now()
	r.logger.Debugw(
		"waiting for OCR worker",
		"request_id", requestID,
		"image_name", filepath.Base(imagePath),
	)
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		r.logger.Warnw(
			"OCR worker wait canceled",
			"request_id", requestID,
			"wait_ms", time.Since(waitStartedAt).Milliseconds(),
			"error", ctx.Err(),
		)
		return nil, ctx.Err()
	}
	r.logger.Debugw(
		"OCR worker acquired",
		"request_id", requestID,
		"wait_ms", time.Since(waitStartedAt).Milliseconds(),
	)

	workingDirectory := filepath.Dir(imagePath)
	outputDirectory := filepath.Join(workingDirectory, "output")
	if err := os.Mkdir(outputDirectory, 0o700); err != nil {
		return nil, fmt.Errorf("create OCR output directory: %w", err)
	}

	arguments := []string{
		r.scriptPath,
		filepath.Base(imagePath),
		"--output",
		filepath.Base(outputDirectory),
		"--class-icons",
		r.classIconsPath,
		"--lang",
		r.language,
		"--cell-recognition-model",
		r.cellRecognitionModel,
		"--family-recognition-model",
		r.familyRecognitionModel,
	}
	command := exec.CommandContext(ctx, r.pythonBin, arguments...)
	command.Dir = workingDirectory
	command.Env = append(os.Environ(), "PYTHONUNBUFFERED=1")

	var processOutput bytes.Buffer
	command.Stdout = &processOutput
	command.Stderr = &processOutput

	processStartedAt := time.Now()
	r.logger.Infow(
		"Python OCR process started",
		"request_id", requestID,
		"image_name", filepath.Base(imagePath),
	)
	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			r.logger.Errorw(
				"Python OCR process timed out",
				"request_id", requestID,
				"duration_ms", time.Since(processStartedAt).Milliseconds(),
			)
			return nil, context.DeadlineExceeded
		}
		r.logger.Errorw(
			"Python OCR process failed",
			"request_id", requestID,
			"duration_ms", time.Since(processStartedAt).Milliseconds(),
			"error", err,
		)
		failure := &processError{
			err:    err,
			output: tail(processOutput.String(), 6000),
		}
		return nil, fmt.Errorf("%w: %w", ports.ErrUnprocessableScoreboard, failure)
	}

	stem := imagePath[:len(imagePath)-len(filepath.Ext(imagePath))]
	resultPath := filepath.Join(outputDirectory, filepath.Base(stem)+".json")
	result, err := os.ReadFile(resultPath)
	if err != nil {
		return nil, fmt.Errorf("read OCR JSON result: %w", err)
	}
	if !json.Valid(result) {
		return nil, fmt.Errorf("OCR script produced invalid JSON")
	}
	r.logger.Infow(
		"Python OCR process completed",
		"request_id", requestID,
		"duration_ms", time.Since(processStartedAt).Milliseconds(),
		"result_bytes", len(result),
	)
	return result, nil
}

func tail(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
