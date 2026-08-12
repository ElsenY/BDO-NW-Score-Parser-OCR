package helper

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

type decodeRequest struct {
	Name string `json:"name"`
}

func TestDecodeStrictJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		contentType string
		body        string
		maximum     int
		wantStatus  int
	}{
		{name: "valid", contentType: "application/json; charset=utf-8", body: `{"name":"player"}`, maximum: 1024, wantStatus: fiber.StatusNoContent},
		{name: "wrong content type", contentType: "text/plain", body: `{}`, maximum: 1024, wantStatus: fiber.StatusUnsupportedMediaType},
		{name: "unknown field", contentType: "application/json", body: `{"unknown":true}`, maximum: 1024, wantStatus: fiber.StatusBadRequest},
		{name: "trailing value", contentType: "application/json", body: `{"name":"player"}{}`, maximum: 1024, wantStatus: fiber.StatusBadRequest},
		{name: "too large", contentType: "application/json", body: `{"name":"player"}`, maximum: 2, wantStatus: fiber.StatusBadRequest},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			app := fiber.New()
			app.Post("/", func(c *fiber.Ctx) error {
				var request decodeRequest
				if err := DecodeStrictJSON(c, &request, test.maximum); err != nil {
					return err
				}
				return c.SendStatus(fiber.StatusNoContent)
			})
			httpRequest := httptest.NewRequest("POST", "/", strings.NewReader(test.body))
			httpRequest.Header.Set(fiber.HeaderContentType, test.contentType)
			response, err := app.Test(httpRequest)
			if err != nil {
				t.Fatalf("app.Test() error = %v", err)
			}
			if response.StatusCode != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.StatusCode, test.wantStatus)
			}
		})
	}
}
