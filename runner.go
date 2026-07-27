package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

type ocrRunner interface {
	parse(ctx context.Context, imagePath string) ([]byte, error)
}

type pythonOCRRunner struct {
	pythonBin      string
	scriptPath     string
	classIconsPath string
	slots          chan struct{}
}

type ocrProcessError struct {
	err    error
	output string
}

func (e *ocrProcessError) Error() string {
	if e.output == "" {
		return fmt.Sprintf("OCR process failed: %v", e.err)
	}
	return fmt.Sprintf("OCR process failed: %v\n%s", e.err, e.output)
}

func (e *ocrProcessError) Unwrap() error {
	return e.err
}

func newPythonOCRRunner(
	pythonBin string,
	scriptPath string,
	classIconsPath string,
	concurrency int,
) *pythonOCRRunner {
	return &pythonOCRRunner{
		pythonBin:      pythonBin,
		scriptPath:     scriptPath,
		classIconsPath: classIconsPath,
		slots:          make(chan struct{}, concurrency),
	}
}

func (r *pythonOCRRunner) parse(ctx context.Context, imagePath string) ([]byte, error) {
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
		return nil, &ocrProcessError{
			err:    err,
			output: tail(processOutput.String(), 6000),
		}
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
