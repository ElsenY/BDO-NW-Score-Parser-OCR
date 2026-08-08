package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/gofiber/fiber/v2"
)

// New creates the inbound HTTP adapter and binds its routes to the use case.
func New(parser ports.ScoreboardUseCase, maxUploadBytes int64) *fiber.App {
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
	app.Post("/v1/parse", parseScoreboardHandler(parser, maxUploadBytes))

	return app
}

func parseScoreboardHandler(
	parser ports.ScoreboardUseCase,
	maxUploadBytes int64,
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

		result, err := parser.ParseScoreboard(c.UserContext(), imagePath)
		if err != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				log.Printf("OCR timed out")
				return c.Status(fiber.StatusGatewayTimeout).JSON(fiber.Map{
					"error": "scoreboard OCR timed out",
				})
			case errors.Is(err, ports.ErrUnprocessableScoreboard):
				log.Printf("%v", err)
				return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
					"error": "the uploaded image could not be parsed as a Node War scoreboard",
				})
			default:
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
