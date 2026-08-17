package httpapi

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	errUploadTooLarge   = errors.New("uploaded image is too large")
	errUnsupportedImage = errors.New("unsupported image type")
	filenameCharacters  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

func saveUploadedImage(
	header *multipart.FileHeader,
	directory string,
	maxUploadBytes int64,
) (string, error) {
	if header.Size > maxUploadBytes {
		return "", errUploadTooLarge
	}

	source, err := header.Open()
	if err != nil {
		return "", fmt.Errorf("open multipart image: %w", err)
	}
	defer source.Close()

	signature := make([]byte, 16)
	read, readErr := io.ReadFull(source, signature)
	if readErr != nil &&
		!errors.Is(readErr, io.EOF) &&
		!errors.Is(readErr, io.ErrUnexpectedEOF) {
		return "", fmt.Errorf("read image signature: %w", readErr)
	}

	extension, ok := detectImageExtension(signature[:read])
	if !ok {
		return "", errUnsupportedImage
	}

	stem := safeFilenameStem(header.Filename)
	destinationPath := filepath.Join(directory, stem+extension)
	destination, err := os.OpenFile(
		destinationPath,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0o600,
	)
	if err != nil {
		return "", fmt.Errorf("create temporary image: %w", err)
	}
	defer destination.Close()

	stream := io.MultiReader(bytes.NewReader(signature[:read]), source)
	written, err := io.Copy(destination, io.LimitReader(stream, maxUploadBytes+1))
	if err != nil {
		return "", fmt.Errorf("save temporary image: %w", err)
	}
	if written > maxUploadBytes {
		return "", errUploadTooLarge
	}
	return destinationPath, nil
}

func detectImageExtension(signature []byte) (string, bool) {
	switch {
	case len(signature) >= 8 &&
		bytes.Equal(signature[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return ".png", true
	case len(signature) >= 3 &&
		signature[0] == 0xff && signature[1] == 0xd8 && signature[2] == 0xff:
		return ".jpg", true
	case len(signature) >= 12 &&
		bytes.Equal(signature[:4], []byte("RIFF")) &&
		bytes.Equal(signature[8:12], []byte("WEBP")):
		return ".webp", true
	case len(signature) >= 2 && bytes.Equal(signature[:2], []byte("BM")):
		return ".bmp", true
	case len(signature) >= 4 &&
		(bytes.Equal(signature[:4], []byte{'I', 'I', 0x2a, 0x00}) ||
			bytes.Equal(signature[:4], []byte{'M', 'M', 0x00, 0x2a})):
		return ".tiff", true
	default:
		return "", false
	}
}

func safeFilenameStem(filename string) string {
	filename = filepath.Base(filename)
	stem := strings.TrimSuffix(filename, filepath.Ext(filename))
	stem = filenameCharacters.ReplaceAllString(stem, "_")
	stem = strings.Trim(stem, "._-")
	if stem == "" {
		stem = "scoreboard"
	}
	if len(stem) > 80 {
		stem = stem[:80]
	}
	return stem
}

func safeOriginalFilename(filename string) string {
	filename = strings.ReplaceAll(filename, `\`, "/")
	filename = path.Base(filename)
	filename = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return -1
		}
		return character
	}, filename)
	filename = strings.TrimSpace(filename)
	if filename == "" || filename == "." || filename == "/" {
		return "scoreboard"
	}
	for len(filename) > 255 {
		_, size := utf8.DecodeLastRuneInString(filename)
		filename = filename[:len(filename)-size]
	}
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return "scoreboard"
	}
	return filename
}
