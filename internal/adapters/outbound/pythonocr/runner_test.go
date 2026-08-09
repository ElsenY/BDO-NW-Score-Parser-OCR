package pythonocr

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
)

func TestRunnerReturnsGeneratedJSON(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}

	directory := t.TempDir()
	scriptPath := filepath.Join(directory, "fake_ocr.py")
	script := `
import argparse
import json
from pathlib import Path

parser = argparse.ArgumentParser()
parser.add_argument("input", type=Path)
parser.add_argument("--output", type=Path)
parser.add_argument("--class-icons")
args = parser.parse_args()
args.output.mkdir(exist_ok=True)
(args.output / f"{args.input.stem}.json").write_text(
    json.dumps({"source": str(args.input), "rows": []}),
    encoding="utf-8",
)
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}

	imagePath := filepath.Join(directory, "scoreboard.png")
	if err := os.WriteFile(imagePath, pngBytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := New(python, scriptPath, directory, 1, ports.NopLogger{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := runner.ExtractScoreboard(ctx, imagePath)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}

	var payload struct {
		Source string `json:"source"`
		Rows   []any  `json:"rows"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if payload.Source != "scoreboard.png" {
		t.Fatalf("source = %q, want %q", payload.Source, "scoreboard.png")
	}
	if payload.Rows == nil {
		t.Fatal("rows should be present")
	}
}

func pngBytes() []byte {
	return append(
		[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		[]byte("test")...,
	)
}
