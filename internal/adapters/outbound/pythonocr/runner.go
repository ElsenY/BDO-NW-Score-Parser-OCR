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

	"bdo-node-war-score-parser/internal/core/ports"
)

// Runner adapts the Python OCR script to the core OCREngine port.
type Runner struct {
	pythonBin      string
	scriptPath     string
	classIconsPath string
	slots          chan struct{}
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
	concurrency int,
) *Runner {
	return &Runner{
		pythonBin:      pythonBin,
		scriptPath:     scriptPath,
		classIconsPath: classIconsPath,
		slots:          make(chan struct{}, concurrency),
	}
}

func (r *Runner) ExtractScoreboard(
	ctx context.Context,
	imagePath string,
) ([]byte, error) {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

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
	}
	command := exec.CommandContext(ctx, r.pythonBin, arguments...)
	command.Dir = workingDirectory
	command.Env = append(os.Environ(), "PYTHONUNBUFFERED=1")

	var processOutput bytes.Buffer
	command.Stdout = &processOutput
	command.Stderr = &processOutput

	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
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
	return result, nil
}

func tail(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[len(value)-limit:]
}
