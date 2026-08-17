package httpapi

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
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
	return newApp(parser, nil, nil, nil, nil, nil, maxUploadBytes, 1, logger)
}

func NewWithPersistence(
	parser ports.ScoreboardUseCase,
	importJobs ports.ScoreboardImportJobUseCase,
	nodeWarReader ports.NodeWarReadUseCase,
	identityVerifier ports.IdentityVerifier,
	maxUploadBytes int64,
	maxBatchImages int,
	logger ports.Logger,
) *fiber.App {
	return newApp(
		parser,
		importJobs,
		nodeWarReader,
		identityVerifier,
		nil,
		nil,
		maxUploadBytes,
		maxBatchImages,
		logger,
	)
}

func NewWithAuthentication(
	parser ports.ScoreboardUseCase,
	importJobs ports.ScoreboardImportJobUseCase,
	nodeWarReader ports.NodeWarReadUseCase,
	identityVerifier ports.IdentityVerifier,
	auth ports.AuthUseCase,
	authLimiter *AuthRateLimiter,
	maxUploadBytes int64,
	maxBatchImages int,
	logger ports.Logger,
) *fiber.App {
	return newApp(
		parser,
		importJobs,
		nodeWarReader,
		identityVerifier,
		auth,
		authLimiter,
		maxUploadBytes,
		maxBatchImages,
		logger,
	)
}

func newApp(
	parser ports.ScoreboardUseCase,
	importJobs ports.ScoreboardImportJobUseCase,
	nodeWarReader ports.NodeWarReadUseCase,
	identityVerifier ports.IdentityVerifier,
	auth ports.AuthUseCase,
	authLimiter *AuthRateLimiter,
	maxUploadBytes int64,
	maxBatchImages int,
	logger ports.Logger,
) *fiber.App {
	if logger == nil {
		logger = ports.NopLogger{}
	}
	// Leave room for multipart headers while MAX_UPLOAD_MB caps the combined
	// request body. Each image is checked again while it is streamed to disk.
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
	if auth != nil {
		app.Post("/v1/auth/register", registerHandler(auth, authLimiter))
		app.Post("/v1/auth/login", loginHandler(auth, authLimiter))
		app.Post("/v1/auth/refresh", refreshHandler(auth, authLimiter))
	}
	if importJobs != nil && nodeWarReader != nil && identityVerifier != nil {
		app.Post(
			"/v1/node-wars",
			importScoreboardHandler(
				parser,
				importJobs,
				identityVerifier,
				maxUploadBytes,
				maxBatchImages,
				logger,
			),
		)
		app.Get(
			"/v1/node-wars",
			listNodeWarsHandler(nodeWarReader, identityVerifier, logger),
		)
		app.Get(
			"/v1/node-wars/jobs",
			importJobListHandler(importJobs, identityVerifier, logger),
		)
		app.Get(
			"/v1/node-wars/jobs/:jobID",
			importJobHandler(importJobs, identityVerifier, logger),
		)
		app.Get(
			"/v1/node-wars/:nodeWarID",
			nodeWarScoresHandler(nodeWarReader, identityVerifier, logger),
		)
	}

	return app
}

func listNodeWarsHandler(
	reader ports.NodeWarReadUseCase,
	identityVerifier ports.IdentityVerifier,
	logger ports.Logger,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ownerID, err := authenticatedOwner(c, identityVerifier, logger)
		if err != nil {
			return err
		}
		nodeWars, err := reader.ListNodeWars(c.UserContext(), ownerID)
		if err != nil {
			logger.Errorw(
				"node war list read failed",
				"request_id", requestID(c),
				"error", err,
			)
			return fiber.NewError(
				fiber.StatusInternalServerError,
				"could not list node wars",
			)
		}
		return c.JSON(nodeWars)
	}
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
	importJobs ports.ScoreboardImportJobUseCase,
	identityVerifier ports.IdentityVerifier,
	maxUploadBytes int64,
	maxBatchImages int,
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

		ownerID, err := authenticatedOwner(c, identityVerifier, logger)
		if err != nil {
			return err
		}

		uploads, batchResponse, err := receiveAuthenticatedUploads(
			c,
			maxUploadBytes,
			maxBatchImages,
		)
		if err != nil {
			return sendBatchUploadError(
				c,
				err,
				maxUploadBytes,
				maxBatchImages,
				logger,
			)
		}

		jobUploads := make([]ports.ImportJobUpload, len(uploads))
		for index, upload := range uploads {
			logAcceptedUpload(c, upload.imagePath, logger)
			jobUploads[index] = ports.ImportJobUpload{
				ImagePath:        upload.imagePath,
				OriginalFilename: upload.originalFilename,
				RequestID:        requestID(c),
				Cleanup:          upload.cleanup,
			}
		}
		jobs, err := importJobs.Enqueue(c.UserContext(), ownerID, jobUploads)
		if err != nil {
			logger.Errorw(
				"scoreboard import queue failed",
				"request_id", requestID(c),
				"image_count", len(uploads),
				"error", err,
			)
			return fiber.NewError(
				fiber.StatusInternalServerError,
				"could not create image processing jobs",
			)
		}
		accepted := make([]acceptedImportJob, len(jobs))
		for index := range jobs {
			accepted[index] = newAcceptedImportJob(jobs[index])
		}
		if !batchResponse {
			return c.Status(fiber.StatusAccepted).JSON(accepted[0])
		}
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
			"jobs":  accepted,
			"count": len(accepted),
		})
	}
}

type acceptedImportJob struct {
	JobID            string                 `json:"job_id"`
	OriginalFilename string                 `json:"original_filename"`
	Status           domain.ImportJobStatus `json:"status"`
	StatusURL        string                 `json:"status_url"`
	SubmittedAt      time.Time              `json:"submitted_at"`
}

func newAcceptedImportJob(job domain.ImportJob) acceptedImportJob {
	return acceptedImportJob{
		JobID:            job.ID,
		OriginalFilename: job.OriginalFilename,
		Status:           job.Status,
		StatusURL:        "/v1/node-wars/jobs/" + job.ID,
		SubmittedAt:      job.SubmittedAt,
	}
}

func importJobHandler(
	importJobs ports.ScoreboardImportJobUseCase,
	identityVerifier ports.IdentityVerifier,
	logger ports.Logger,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ownerID, err := authenticatedOwner(c, identityVerifier, logger)
		if err != nil {
			return err
		}
		job, err := importJobs.Get(c.UserContext(), ownerID, c.Params("jobID"))
		if errors.Is(err, ports.ErrImportJobNotFound) {
			return fiber.NewError(fiber.StatusNotFound, "import job not found")
		}
		if err != nil {
			logger.Errorw(
				"import job read failed",
				"request_id", requestID(c),
				"job_id", c.Params("jobID"),
				"error", err,
			)
			return fiber.NewError(
				fiber.StatusInternalServerError,
				"could not read import job",
			)
		}
		return c.JSON(job)
	}
}

const (
	defaultImportJobListLimit = 50
	maximumImportJobListLimit = 100
)

func importJobListHandler(
	importJobs ports.ScoreboardImportJobUseCase,
	identityVerifier ports.IdentityVerifier,
	logger ports.Logger,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ownerID, err := authenticatedOwner(c, identityVerifier, logger)
		if err != nil {
			return err
		}
		limit := defaultImportJobListLimit
		if value := strings.TrimSpace(c.Query("limit")); value != "" {
			limit, err = strconv.Atoi(value)
			if err != nil || limit < 1 || limit > maximumImportJobListLimit {
				return fiber.NewError(
					fiber.StatusBadRequest,
					"limit must be an integer between 1 and 100",
				)
			}
		}
		jobs, err := importJobs.List(c.UserContext(), ownerID, limit)
		if err != nil {
			logger.Errorw(
				"import job list read failed",
				"request_id", requestID(c),
				"error", err,
			)
			return fiber.NewError(
				fiber.StatusInternalServerError,
				"could not list import jobs",
			)
		}
		return c.JSON(jobs)
	}
}

func nodeWarScoresHandler(
	reader ports.NodeWarReadUseCase,
	identityVerifier ports.IdentityVerifier,
	logger ports.Logger,
) fiber.Handler {
	return func(c *fiber.Ctx) error {
		ownerID, err := authenticatedOwner(c, identityVerifier, logger)
		if err != nil {
			return err
		}
		scores, err := reader.GetNodeWarScores(
			c.UserContext(),
			ownerID,
			c.Params("nodeWarID"),
		)
		if errors.Is(err, ports.ErrNodeWarNotFound) {
			return fiber.NewError(fiber.StatusNotFound, "node war not found")
		}
		if err != nil {
			logger.Errorw(
				"node war scores read failed",
				"request_id", requestID(c),
				"error", err,
			)
			return fiber.NewError(
				fiber.StatusInternalServerError,
				"could not read node war scores",
			)
		}
		return c.JSON(scores)
	}
}

func authenticatedOwner(
	c *fiber.Ctx,
	identityVerifier ports.IdentityVerifier,
	logger ports.Logger,
) (string, error) {
	accessToken, ok := bearerToken(c.Get(fiber.HeaderAuthorization))
	if !ok {
		logger.Warnw(
			"malformed authorization header",
			"request_id", requestID(c),
		)
		return "", fiber.NewError(
			fiber.StatusUnauthorized,
			"a valid bearer access token is required",
		)
	}
	authStartedAt := time.Now()
	logger.Infow(
		"access token verification started",
		"request_id", requestID(c),
	)
	ownerID, err := identityVerifier.VerifyAccessToken(c.UserContext(), accessToken)
	if errors.Is(err, ports.ErrUnauthenticated) {
		logger.Warnw(
			"access token rejected",
			"request_id", requestID(c),
			"duration_ms", time.Since(authStartedAt).Milliseconds(),
		)
		return "", fiber.NewError(
			fiber.StatusUnauthorized,
			"the access token is invalid or expired",
		)
	}
	if err != nil {
		logger.Errorw(
			"access token verification failed",
			"request_id", requestID(c),
			"duration_ms", time.Since(authStartedAt).Milliseconds(),
			"error", err,
		)
		return "", fiber.NewError(
			fiber.StatusServiceUnavailable,
			"authentication service is unavailable",
		)
	}
	logger.Infow(
		"access token verified",
		"request_id", requestID(c),
		"duration_ms", time.Since(authStartedAt).Milliseconds(),
		"user_id", ownerID,
	)
	return ownerID, nil
}

var (
	errImageRequired  = errors.New("multipart image is required")
	errImagesRequired = errors.New("multipart images are required")
	errTooManyImages  = errors.New("too many uploaded images")
)

type stagedUpload struct {
	imagePath        string
	originalFilename string
	cleanup          func()
}

func receiveUploadedImage(
	c *fiber.Ctx,
	maxUploadBytes int64,
) (string, func(), error) {
	upload, err := c.FormFile("image")
	if err != nil {
		return "", func() {}, errImageRequired
	}
	return stageUploadedImage(upload, maxUploadBytes)
}

func receiveAuthenticatedUploads(
	c *fiber.Ctx,
	maxUploadBytes int64,
	maxBatchImages int,
) ([]stagedUpload, bool, error) {
	form, err := c.MultipartForm()
	if err != nil {
		return nil, false, errImagesRequired
	}
	uploads := form.File["images"]
	batchResponse := len(uploads) > 0
	if !batchResponse {
		uploads = form.File["image"]
		if len(uploads) > 1 {
			uploads = uploads[:1]
		}
	}
	if len(uploads) == 0 {
		return nil, batchResponse, errImagesRequired
	}
	if maxBatchImages < 1 || len(uploads) > maxBatchImages {
		return nil, batchResponse, errTooManyImages
	}

	staged := make([]stagedUpload, 0, len(uploads))
	for _, upload := range uploads {
		imagePath, cleanup, err := stageUploadedImage(upload, maxUploadBytes)
		if err != nil {
			for _, existing := range staged {
				existing.cleanup()
			}
			return nil, batchResponse, err
		}
		staged = append(staged, stagedUpload{
			imagePath:        imagePath,
			originalFilename: safeOriginalFilename(upload.Filename),
			cleanup:          cleanup,
		})
	}
	return staged, batchResponse, nil
}

func stageUploadedImage(
	upload *multipart.FileHeader,
	maxUploadBytes int64,
) (string, func(), error) {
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

func sendBatchUploadError(
	c *fiber.Ctx,
	err error,
	maxUploadBytes int64,
	maxBatchImages int,
	logger ports.Logger,
) error {
	switch {
	case errors.Is(err, errImagesRequired):
		logger.Warnw("image batch upload missing", "request_id", requestID(c))
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "multipart form field \"images\" is required",
		})
	case errors.Is(err, errTooManyImages):
		logger.Warnw(
			"image batch upload contains too many files",
			"request_id", requestID(c),
			"max_batch_images", maxBatchImages,
		)
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf(
				"no more than %d images may be uploaded at once",
				maxBatchImages,
			),
		})
	default:
		return sendUploadError(c, err, maxUploadBytes, logger)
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
