package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// DecodeStrictJSON validates the content type and body size, rejects unknown
// fields and trailing JSON values, and decodes one JSON object.
func DecodeStrictJSON(c *fiber.Ctx, destination any, maximumBytes int) error {
	contentType := strings.TrimSpace(strings.Split(c.Get(fiber.HeaderContentType), ";")[0])
	if !strings.EqualFold(contentType, fiber.MIMEApplicationJSON) {
		return fiber.NewError(
			fiber.StatusUnsupportedMediaType,
			"content type must be application/json",
		)
	}
	body := c.Body()
	if len(body) == 0 || maximumBytes <= 0 || len(body) > maximumBytes {
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON request")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON request")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fiber.NewError(fiber.StatusBadRequest, "invalid JSON request")
	}
	return nil
}
