package httpapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// New creates the inbound HTTP adapter and binds its routes to the use case.
func New(
	parser ports.ScoreboardUseCase,
	maxUploadBytes int64,
	logger ports.Logger,
) *fiber.App {
	return newApp(parser, nil, nil, maxUploadBytes, logger)
}

func NewWithPersistence(
	parser ports.ScoreboardUseCase,
	importer ports.ScoreboardImportUseCase,
	identityVerifier ports.IdentityVerifier,
	maxUploadBytes int64,
	logger ports.Logger,
) *fiber.App {
	return newApp(parser, importer, identityVerifier, maxUploadBytes, logger)
}

func newApp(
	parser ports.ScoreboardUseCase,
	importer ports.ScoreboardImportUseCase,
	identityVerifier ports.IdentityVerifier,
	maxUploadBytes int64,
	logger ports.Logger,
) *fiber.App {
	if logger == nil {
		logger = ports.NopLogger{}
	}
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
	app.Use(requestLoggingMiddleware(logger))

	app.Get("/healthz", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok"})
	})
	app.Post("/v1/parse", parseScoreboardHandler(parser, maxUploadBytes, logger))
	if importer != nil && identityVerifier != nil {
		app.Post(
			"/v1/node-wars",
			importScoreboardHandler(
				parser,
				importer,
				identityVerifier,
				maxUploadBytes,
				logger,
			),
		)
	}

	return app
}

func parseScoreboardHandler(
	parser ports.ScoreboardUseCase,
	maxUploadBytes int64,
	logger ports.Logger,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		imagePath, cleanup, err := receiveUploadedImage(c, maxUploadBytes)
		if err != nil {
			return sendUploadError(c, err, maxUploadBytes, logger)
		}
		defer cleanup()
		logAcceptedUpload(c, imagePath, logger)

		result, err := parser.ParseScoreboard(c.UserContext(), imagePath)
		if err != nil {
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				logger.Warnw(
					"parse-only request timed out",
					"request_id", requestID(c),
				)
				return c.Status(fiber.StatusGatewayTimeout).JSON(fiber.Map{
					"error": "scoreboard OCR timed out",
				})
			case errors.Is(err, ports.ErrUnprocessableScoreboard):
				logger.Warnw(
					"uploaded image was not a parseable scoreboard",
					"request_id", requestID(c),
					"error", err,
				)
				return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
					"error": "the uploaded image could not be parsed as a Node War scoreboard",
				})
			default:
				logger.Errorw(
					"parse-only request failed",
					"request_id", requestID(c),
					"error", err,
				)
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"error": "could not read the OCR result",
				})
			}
		}

		logger.Infow(
			"parse-only response ready",
			"request_id", requestID(c),
			"response_bytes", len(result),
		)
		c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		return c.Send(result)
	}
}

func importScoreboardHandler(
	parser ports.ScoreboardUseCase,
	importer ports.ScoreboardImportUseCase,
	identityVerifier ports.IdentityVerifier,
	maxUploadBytes int64,
	logger ports.Logger,
) fiber.Handler {
	parseOnly := parseScoreboardHandler(parser, maxUploadBytes, logger)

	return func(c *fiber.Ctx) error {
		authorization := c.Get(fiber.HeaderAuthorization)
		if strings.TrimSpace(authorization) == "" {
			logger.Infow(
				"no authorization provided; using parse-only mode",
				"request_id", requestID(c),
			)
			return parseOnly(c)
		}

		accessToken, ok := bearerToken(authorization)
		if !ok {
			logger.Warnw(
				"malformed authorization header",
				"request_id", requestID(c),
			)
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "a valid bearer access token is required",
			})
		}
		authStartedAt := time.Now()
		logger.Infow(
			"access token verification started",
			"request_id", requestID(c),
		)
		ownerID, err := identityVerifier.VerifyAccessToken(c.UserContext(), accessToken)
		if err != nil {
			if errors.Is(err, ports.ErrUnauthenticated) {
				logger.Warnw(
					"access token rejected",
					"request_id", requestID(c),
					"duration_ms", time.Since(authStartedAt).Milliseconds(),
				)
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
					"error": "the access token is invalid or expired",
				})
			}
			logger.Errorw(
				"access token verification failed",
				"request_id", requestID(c),
				"duration_ms", time.Since(authStartedAt).Milliseconds(),
				"error", err,
			)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "authentication service is unavailable",
			})
		}
		logger.Infow(
			"access token verified",
			"request_id", requestID(c),
			"duration_ms", time.Since(authStartedAt).Milliseconds(),
			"user_id", ownerID,
		)

		imagePath, cleanup, err := receiveUploadedImage(c, maxUploadBytes)
		if err != nil {
			return sendUploadError(c, err, maxUploadBytes, logger)
		}
		defer cleanup()
		logAcceptedUpload(c, imagePath, logger)

		importStartedAt := time.Now()
		logger.Infow(
			"scoreboard import started",
			"request_id", requestID(c),
		)
		result, err := importer.ImportScoreboard(
			c.UserContext(),
			ownerID,
			imagePath,
			filepath.Base(imagePath),
		)
		if err != nil {
			return sendImportError(c, err, logger)
		}
		logger.Infow(
			"scoreboard import completed",
			"request_id", requestID(c),
			"duration_ms", time.Since(importStartedAt).Milliseconds(),
			"node_war_id", result.ID,
			"player_count", result.PlayerCount,
			"needs_review", result.NeedsReview,
		)
		return c.Status(fiber.StatusCreated).JSON(result)
	}
}

var errImageRequired = errors.New("multipart image is required")

func receiveUploadedImage(
	c *fiber.Ctx,
	maxUploadBytes int64,
) (string, func(), error) {
	upload, err := c.FormFile("image")
	if err != nil {
		return "", func() {}, errImageRequired
	}

	temporaryDirectory, err := os.MkdirTemp("", "bdo-node-war-ocr-*")
	if err != nil {
		return "", func() {}, fmt.Errorf("create request temp directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(temporaryDirectory) }

	imagePath, err := saveUploadedImage(upload, temporaryDirectory, maxUploadBytes)
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	return imagePath, cleanup, nil
}

func sendUploadError(
	c *fiber.Ctx,
	err error,
	maxUploadBytes int64,
	logger ports.Logger,
) error {
	switch {
	case errors.Is(err, errImageRequired):
		logger.Warnw("image upload missing", "request_id", requestID(c))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "multipart form field \"image\" is required",
		})
	case errors.Is(err, errUploadTooLarge):
		logger.Warnw("image upload too large", "request_id", requestID(c))
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
			"error": fmt.Sprintf(
				"image exceeds the %d MB upload limit",
				maxUploadBytes/(1024*1024),
			),
		})
	case errors.Is(err, errUnsupportedImage):
		logger.Warnw("unsupported image upload", "request_id", requestID(c))
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{
			"error": "image must be PNG, JPEG, WebP, BMP, or TIFF",
		})
	default:
		logger.Errorw(
			"image upload failed",
			"request_id", requestID(c),
			"error", err,
		)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "could not save uploaded image",
		})
	}
}

func sendImportError(c *fiber.Ctx, err error, logger ports.Logger) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		logger.Warnw("scoreboard import timed out", "request_id", requestID(c))
		return c.Status(fiber.StatusGatewayTimeout).JSON(fiber.Map{
			"error": "scoreboard OCR timed out",
		})
	case errors.Is(err, ports.ErrUnprocessableScoreboard):
		logger.Warnw(
			"uploaded image was not a parseable scoreboard",
			"request_id", requestID(c),
			"error", err,
		)
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
			"error": "the uploaded image could not be parsed as a Node War scoreboard",
		})
	case errors.Is(err, domain.ErrInvalidOCRResult):
		logger.Warnw(
			"parsed scoreboard contained invalid values",
			"request_id", requestID(c),
			"error", err,
		)
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
			"error": "the parsed scoreboard contains invalid values",
		})
	default:
		logger.Errorw(
			"scoreboard import failed",
			"request_id", requestID(c),
			"error", err,
		)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "could not save the parsed scoreboard",
		})
	}
}

func requestLoggingMiddleware(logger ports.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		requestIDValue := strings.TrimSpace(c.Get("X-Request-ID"))
		if requestIDValue == "" || len(requestIDValue) > 128 {
			requestIDValue = uuid.NewString()
		}
		c.Set("X-Request-ID", requestIDValue)
		c.SetUserContext(ports.WithRequestID(c.UserContext(), requestIDValue))

		startedAt := time.Now()
		logger.Infow(
			"HTTP request started",
			"request_id", requestIDValue,
			"method", c.Method(),
			"path", c.Path(),
		)
		err := c.Next()
		status := c.Response().StatusCode()
		if err != nil {
			var fiberError *fiber.Error
			if errors.As(err, &fiberError) {
				status = fiberError.Code
			}
			logger.Errorw(
				"HTTP request failed",
				"request_id", requestIDValue,
				"method", c.Method(),
				"path", c.Path(),
				"status", status,
				"duration_ms", time.Since(startedAt).Milliseconds(),
				"error", err,
			)
			return err
		}
		logger.Infow(
			"HTTP request completed",
			"request_id", requestIDValue,
			"method", c.Method(),
			"path", c.Path(),
			"status", status,
			"duration_ms", time.Since(startedAt).Milliseconds(),
		)
		return nil
	}
}

func logAcceptedUpload(c *fiber.Ctx, imagePath string, logger ports.Logger) {
	fields := []any{
		"request_id", requestID(c),
		"image_name", filepath.Base(imagePath),
	}
	if imageInfo, err := os.Stat(imagePath); err == nil {
		fields = append(fields, "size_bytes", imageInfo.Size())
	}
	logger.Infow("image upload accepted", fields...)
}

func requestID(c *fiber.Ctx) string {
	return ports.RequestID(c.UserContext())
}

func bearerToken(authorization string) (string, bool) {
	parts := strings.Fields(authorization)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}
