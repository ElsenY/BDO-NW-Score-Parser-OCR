package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/gofiber/fiber/v2"
)

type fakeAuthUseCase struct {
	registration domain.RegistrationResult
	registerErr  error
	session      domain.AuthSession
	loginErr     error
	email        string
	username     string
	password     string
}

func (f *fakeAuthUseCase) Register(
	_ context.Context,
	email string,
	username string,
	password string,
) (domain.RegistrationResult, error) {
	f.email = email
	f.username = username
	f.password = password
	return f.registration, f.registerErr
}

func (f *fakeAuthUseCase) Login(
	_ context.Context,
	username string,
	password string,
) (domain.AuthSession, error) {
	f.username = username
	f.password = password
	return f.session, f.loginErr
}

func authTestApp(auth ports.AuthUseCase, limiter *AuthRateLimiter) *fiber.App {
	return NewWithAuthentication(
		&fakeScoreboardUseCase{},
		nil,
		nil,
		nil,
		auth,
		limiter,
		1024*1024,
		1,
		ports.NopLogger{},
	)
}

func authJSONRequest(t *testing.T, path string, payload any) *http.Request {
	t.Helper()
	content, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(content))
	request.Header.Set("Content-Type", "application/json")
	return request
}

func TestRegisterReturnsConfirmationRequired(t *testing.T) {
	auth := &fakeAuthUseCase{registration: domain.RegistrationResult{
		ConfirmationRequired: true,
	}}
	app := authTestApp(auth, nil)
	response, err := app.Test(authJSONRequest(t, "/v1/auth/register", map[string]string{
		"email": "player@example.com", "username": "PlayerOne", "password": "password123",
	}), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusAccepted || auth.username != "PlayerOne" {
		t.Fatalf("status = %d, username = %q", response.StatusCode, auth.username)
	}
}

func TestLoginReturnsSessionWithoutCaching(t *testing.T) {
	auth := &fakeAuthUseCase{session: domain.AuthSession{
		AccessToken: "access-token", RefreshToken: "refresh-token", TokenType: "bearer", ExpiresIn: 3600,
	}}
	app := authTestApp(auth, nil)
	response, err := app.Test(authJSONRequest(t, "/v1/auth/login", map[string]string{
		"username": "PlayerOne", "password": "password123",
	}), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, cache-control = %q", response.StatusCode, response.Header.Get("Cache-Control"))
	}
}

func TestLoginReturnsGenericCredentialError(t *testing.T) {
	auth := &fakeAuthUseCase{loginErr: ports.ErrInvalidCredentials}
	app := authTestApp(auth, nil)
	response, err := app.Test(authJSONRequest(t, "/v1/auth/login", map[string]string{
		"username": "MissingUser", "password": "password123",
	}), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestLoginRejectsUnknownJSONFields(t *testing.T) {
	app := authTestApp(&fakeAuthUseCase{}, nil)
	response, err := app.Test(authJSONRequest(t, "/v1/auth/login", map[string]string{
		"username": "PlayerOne", "password": "password123", "unexpected": "value",
	}), -1)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestLoginRateLimitIsCaseInsensitive(t *testing.T) {
	auth := &fakeAuthUseCase{loginErr: errors.New("upstream unavailable")}
	limiter := NewAuthRateLimiter(time.Minute, 10, 1, 10)
	app := authTestApp(auth, limiter)
	first, err := app.Test(authJSONRequest(t, "/v1/auth/login", map[string]string{
		"username": "PlayerOne", "password": "password123",
	}), -1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.Test(authJSONRequest(t, "/v1/auth/login", map[string]string{
		"username": "playerone", "password": "password123",
	}), -1)
	if err != nil {
		t.Fatal(err)
	}
	if first.StatusCode != http.StatusServiceUnavailable || second.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("statuses = %d, %d", first.StatusCode, second.StatusCode)
	}
}
