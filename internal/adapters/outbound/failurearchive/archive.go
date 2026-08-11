package failurearchive

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/google/uuid"
)

type Archive struct {
	root string
}

var _ ports.ParseFailureArchiver = (*Archive)(nil)

type diagnostic struct {
	RequestID        string `json:"request_id,omitempty"`
	ArchivedAt       string `json:"archived_at"`
	Stage            string `json:"stage"`
	Error            string `json:"error"`
	ImageFile        string `json:"image_file"`
	DataFile         string `json:"data_file,omitempty"`
	PartialOutputDir string `json:"partial_output_dir,omitempty"`
}

func New(root string) (*Archive, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, fmt.Errorf("failed-output directory must not be empty")
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve failed-output directory: %w", err)
	}
	if info, err := os.Stat(absoluteRoot); err == nil && !info.IsDir() {
		return nil, fmt.Errorf("failed-output path is not a directory: %s", absoluteRoot)
	} else if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("inspect failed-output directory: %w", err)
	}
	return &Archive{root: absoluteRoot}, nil
}

func (a *Archive) ArchiveParseFailure(
	ctx context.Context,
	imagePath string,
	stage string,
	data []byte,
	cause error,
) (string, error) {
	archiveContext := context.WithoutCancel(ctx)
	if err := os.MkdirAll(a.root, 0o700); err != nil {
		return "", fmt.Errorf("create failed-output root: %w", err)
	}

	archiveName := time.Now().UTC().Format("20060102T150405.000000000Z") + "_" + uuid.NewString()
	archivePath := filepath.Join(a.root, archiveName)
	if err := os.Mkdir(archivePath, 0o700); err != nil {
		return "", fmt.Errorf("create failed-output archive: %w", err)
	}

	imageName := "image" + safeImageExtension(imagePath)
	if err := copyRegularFile(imagePath, filepath.Join(archivePath, imageName)); err != nil {
		return archivePath, fmt.Errorf("archive failed image: %w", err)
	}

	details := diagnostic{
		RequestID:  ports.RequestID(ctx),
		ArchivedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Stage:      stage,
		Error:      errorMessage(cause),
		ImageFile:  imageName,
	}
	if len(data) > 0 {
		dataName := "ocr_data.bin"
		if json.Valid(data) {
			dataName = "ocr_data.json"
		}
		if err := os.WriteFile(filepath.Join(archivePath, dataName), data, 0o600); err != nil {
			return archivePath, fmt.Errorf("archive OCR data: %w", err)
		}
		details.DataFile = dataName
	}

	partialSource := filepath.Join(filepath.Dir(imagePath), "output")
	partialDestination := filepath.Join(archivePath, "partial_output")
	copied, err := copyDirectory(archiveContext, partialSource, partialDestination)
	if err != nil {
		return archivePath, fmt.Errorf("archive partial OCR output: %w", err)
	}
	if copied {
		details.PartialOutputDir = "partial_output"
	}

	diagnosticJSON, err := json.MarshalIndent(details, "", "  ")
	if err != nil {
		return archivePath, fmt.Errorf("encode failure diagnostic: %w", err)
	}
	diagnosticJSON = append(diagnosticJSON, '\n')
	if err := os.WriteFile(
		filepath.Join(archivePath, "diagnostic.json"),
		diagnosticJSON,
		0o600,
	); err != nil {
		return archivePath, fmt.Errorf("write failure diagnostic: %w", err)
	}
	return archivePath, nil
}

func copyDirectory(ctx context.Context, source string, destination string) (bool, error) {
	info, err := os.Stat(source)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, nil
	}

	copied := false
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		relativePath, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		targetPath := filepath.Join(destination, relativePath)
		if entry.IsDir() {
			return os.MkdirAll(targetPath, 0o700)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := copyRegularFile(path, targetPath); err != nil {
			return err
		}
		copied = true
		return nil
	})
	if err == nil && !copied {
		_ = os.RemoveAll(destination)
	}
	return copied, err
}

func copyRegularFile(source string, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("source is not a regular file")
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		return err
	}
	return output.Close()
}

func safeImageExtension(imagePath string) string {
	extension := strings.ToLower(filepath.Ext(imagePath))
	switch extension {
	case ".png", ".jpg", ".jpeg", ".webp", ".bmp", ".tif", ".tiff":
		return extension
	default:
		return ".bin"
	}
}

func errorMessage(err error) string {
	if err == nil {
		return "unknown parse failure"
	}
	return err.Error()
}
