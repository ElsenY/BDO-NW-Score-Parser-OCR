package failurearchive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"bdo-node-war-score-parser/internal/core/ports"
)

func TestArchiveParseFailurePreservesImageDataDiagnosticAndPartialOutput(t *testing.T) {
	workingDirectory := t.TempDir()
	image := []byte("failed image bytes")
	imagePath := filepath.Join(workingDirectory, "score.png")
	if err := os.WriteFile(imagePath, image, 0o600); err != nil {
		t.Fatal(err)
	}
	outputDirectory := filepath.Join(workingDirectory, "output")
	if err := os.Mkdir(outputDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	partial := []byte("family_name,enemy_kill\n")
	if err := os.WriteFile(
		filepath.Join(outputDirectory, "score.csv"),
		partial,
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(t.TempDir(), "failed")
	archive, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"rows":[]}`)
	ctx := ports.WithRequestID(context.Background(), "request-123")
	archivePath, err := archive.ArchiveParseFailure(
		ctx,
		imagePath,
		"normalization",
		data,
		errors.New("invalid rows"),
	)
	if err != nil {
		t.Fatalf("archive failed: %v", err)
	}

	assertFileEquals(t, filepath.Join(archivePath, "image.png"), image)
	assertFileEquals(t, filepath.Join(archivePath, "ocr_data.json"), data)
	assertFileEquals(
		t,
		filepath.Join(archivePath, "partial_output", "score.csv"),
		partial,
	)

	diagnosticBytes, err := os.ReadFile(filepath.Join(archivePath, "diagnostic.json"))
	if err != nil {
		t.Fatal(err)
	}
	var details diagnostic
	if err := json.Unmarshal(diagnosticBytes, &details); err != nil {
		t.Fatalf("invalid diagnostic JSON: %v", err)
	}
	if details.RequestID != "request-123" || details.Stage != "normalization" {
		t.Fatalf("diagnostic = %+v", details)
	}
	if details.ImageFile != "image.png" || details.DataFile != "ocr_data.json" {
		t.Fatalf("diagnostic files = %+v", details)
	}
	if details.PartialOutputDir != "partial_output" || details.Error != "invalid rows" {
		t.Fatalf("diagnostic details = %+v", details)
	}
}

func TestArchiveParseFailureWorksAfterRequestContextTimeout(t *testing.T) {
	imagePath := filepath.Join(t.TempDir(), "score.png")
	if err := os.WriteFile(imagePath, []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive, err := New(filepath.Join(t.TempDir(), "failed"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	archivePath, err := archive.ArchiveParseFailure(
		ctx,
		imagePath,
		"ocr",
		nil,
		context.DeadlineExceeded,
	)
	if err != nil {
		t.Fatalf("archive after timeout failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(archivePath, "diagnostic.json")); err != nil {
		t.Fatal(err)
	}
}

func assertFileEquals(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatalf("%s = %q, want %q", path, actual, expected)
	}
}
