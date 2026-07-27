package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

var (
	errUploadTooLarge   = errors.New("uploaded image is too large")
	errUnsupportedImage = errors.New("unsupported image type")
	filenameCharacters  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

func newApp(runner ocrRunner, maxUploadBytes int64, timeout time.Duration) *fiber.App {
	// Leave room for multipart headers while enforcing the exact file limit
	// again while streaming the uploaded image to disk.
	bodyLimit := maxUploadBytes + 1024*1024
	if bodyLimit > int64(^uint(0)>>1) {
		bodyLimit = int64(^uint(0) >> 1)
	}

	app := fiber.New(fiber.Config{
		AppName:   "BDO Node War Score Parser",
		BodyLimit: int(bodyLimit),
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			message := "internal server error"
			var fiberError *fiber.Error
			if errors.As(err, &fiberError) {
				code = fiberError.Code
				message = fiberError.Message
			}
			return c.Status(code).JSON(fiber.Map{"error": message})
		},
	})

	app.Get("/healthz", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok"})
	})
	app.Post("/v1/parse", parseScoreboardHandler(runner, maxUploadBytes, timeout))

	return app
}

func parseScoreboardHandler(
	runner ocrRunner,
	maxUploadBytes int64,
	timeout time.Duration,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		upload, err := c.FormFile("image")
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "multipart form field \"image\" is required",
			})
		}

		temporaryDirectory, err := os.MkdirTemp("", "bdo-node-war-ocr-*")
		if err != nil {
			log.Printf("create request temp directory: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "could not prepare OCR request",
			})
		}
		defer os.RemoveAll(temporaryDirectory)

		imagePath, err := saveUploadedImage(upload, temporaryDirectory, maxUploadBytes)
		if err != nil {
			switch {
			case errors.Is(err, errUploadTooLarge):
				return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
					"error": fmt.Sprintf(
						"image exceeds the %d MB upload limit",
						maxUploadBytes/(1024*1024),
					),
				})
			case errors.Is(err, errUnsupportedImage):
				return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{
					"error": "image must be PNG, JPEG, WebP, BMP, or TIFF",
				})
			default:
				log.Printf("save uploaded image: %v", err)
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"error": "could not save uploaded image",
				})
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		result, err := runner.parse(ctx, imagePath)
		if err != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				log.Printf("OCR timed out after %s", timeout)
				return c.Status(fiber.StatusGatewayTimeout).JSON(fiber.Map{
					"error": "scoreboard OCR timed out",
				})
			default:
				var processError *ocrProcessError
				if errors.As(err, &processError) {
					log.Printf("%v", processError)
					return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
						"error": "the uploaded image could not be parsed as a Node War scoreboard",
					})
				}
				log.Printf("read OCR result: %v", err)
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"error": "could not read the OCR result",
				})
			}
		}

		c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		return c.Send(result)
	}
}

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
