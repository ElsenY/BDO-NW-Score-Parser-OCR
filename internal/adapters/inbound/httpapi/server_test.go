package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

type fakeScoreboardUseCase struct {
	result    []byte
	err       error
	received  []byte
	imageName string
	requestID string
}

type recordingLogger struct {
	messages []string
}

func (l *recordingLogger) Debugw(message string, _ ...any) {
	l.messages = append(l.messages, message)
}
func (l *recordingLogger) Infow(message string, _ ...any) {
	l.messages = append(l.messages, message)
}
func (l *recordingLogger) Warnw(message string, _ ...any) {
	l.messages = append(l.messages, message)
}
func (l *recordingLogger) Errorw(message string, _ ...any) {
	l.messages = append(l.messages, message)
}

func (l *recordingLogger) contains(message string) bool {
	for _, loggedMessage := range l.messages {
		if loggedMessage == message {
			return true
		}
	}
	return false
}

type fakeImporter struct {
	result      domain.ImportedNodeWar
	err         error
	called      bool
	ownerID     string
	sourceFile  string
	imageExists bool
}

func (f *fakeImporter) ImportScoreboard(
	_ context.Context,
	ownerID string,
	imagePath string,
	sourceFile string,
) (domain.ImportedNodeWar, error) {
	f.called = true
	_, statErr := os.Stat(imagePath)
	f.imageExists = statErr == nil
	f.ownerID = ownerID
	f.sourceFile = sourceFile
	return f.result, f.err
}

type fakeIdentityVerifier struct {
	userID string
	err    error
	token  string
}

func (f *fakeIdentityVerifier) VerifyAccessToken(
	_ context.Context,
	accessToken string,
) (string, error) {
	f.token = accessToken
	return f.userID, f.err
}

func (f *fakeScoreboardUseCase) ParseScoreboard(
	ctx context.Context,
	imagePath string,
) ([]byte, error) {
	content, err := os.ReadFile(imagePath)
	if err != nil {
		return nil, err
	}
	f.received = content
	f.imageName = filepath.Base(imagePath)
	f.requestID = ports.RequestID(ctx)
	return f.result, f.err
}

func TestParseScoreboardReturnsOCRJSON(t *testing.T) {
	image := append(
		[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		[]byte("test image bytes")...,
	)
	expected := []byte(`{"date":"2026-07-25","result":"WIN","rows":[]}`)
	useCase := &fakeScoreboardUseCase{result: expected}
	app := New(useCase, 1024*1024, ports.NopLogger{})

	request := multipartRequest(t, "/v1/parse", "image", "../../score board.jpg", image)
	request.Header.Set("X-Request-ID", "test-request-id")
	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, expected) {
		t.Fatalf("body = %s, want %s", body, expected)
	}
	if !bytes.Equal(useCase.received, image) {
		t.Fatalf("use case received different image bytes")
	}
	if useCase.imageName != "score_board.png" {
		t.Fatalf("image name = %q, want %q", useCase.imageName, "score_board.png")
	}
	if useCase.requestID != "test-request-id" {
		t.Fatalf("request ID = %q, want %q", useCase.requestID, "test-request-id")
	}
	if requestID := response.Header.Get("X-Request-ID"); requestID != "test-request-id" {
		t.Fatalf("response request ID = %q, want %q", requestID, "test-request-id")
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("Content-Type = %q", contentType)
	}
}

func TestParseScoreboardRequiresImageField(t *testing.T) {
	app := New(&fakeScoreboardUseCase{}, 1024*1024, ports.NopLogger{})
	request := multipartRequest(t, "/v1/parse", "wrong-field", "score.png", pngBytes())

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
}

func TestParseScoreboardRejectsUnsupportedFiles(t *testing.T) {
	app := New(&fakeScoreboardUseCase{}, 1024*1024, ports.NopLogger{})
	request := multipartRequest(t, "/v1/parse", "image", "not-an-image.png", []byte("hello"))

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf(
			"status = %d, want %d",
			response.StatusCode,
			http.StatusUnsupportedMediaType,
		)
	}
}

func TestParseScoreboardRejectsEmptyFiles(t *testing.T) {
	app := New(&fakeScoreboardUseCase{}, 1024*1024, ports.NopLogger{})
	request := multipartRequest(t, "/v1/parse", "image", "empty.png", nil)

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf(
			"status = %d, want %d",
			response.StatusCode,
			http.StatusUnsupportedMediaType,
		)
	}
}

func TestParseScoreboardMapsOCRFailureToUnprocessableEntity(t *testing.T) {
	useCase := &fakeScoreboardUseCase{
		err: fmt.Errorf("%w: anchor not found", ports.ErrUnprocessableScoreboard),
	}
	app := New(useCase, 1024*1024, ports.NopLogger{})
	request := multipartRequest(t, "/v1/parse", "image", "score.png", pngBytes())

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf(
			"status = %d, want %d",
			response.StatusCode,
			http.StatusUnprocessableEntity,
		)
	}
}

func TestHealthCheck(t *testing.T) {
	logger := &recordingLogger{}
	app := New(&fakeScoreboardUseCase{}, 1024*1024, logger)
	response, err := app.Test(httptest.NewRequest(http.MethodGet, "/healthz", nil), -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	if response.Header.Get("X-Request-ID") == "" {
		t.Fatal("response is missing X-Request-ID")
	}
	if !logger.contains("HTTP request started") || !logger.contains("HTTP request completed") {
		t.Fatalf("request lifecycle messages = %v", logger.messages)
	}
}

func TestImportScoreboardAuthenticatesParsesAndReturnsCreated(t *testing.T) {
	image := pngBytes()
	importer := &fakeImporter{result: domain.ImportedNodeWar{
		ID:          "war-id",
		PlayerCount: 1,
	}}
	verifier := &fakeIdentityVerifier{userID: "user-id"}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		importer,
		verifier,
		1024*1024,
		ports.NopLogger{},
	)
	request := multipartRequest(t, "/v1/node-wars", "image", "../../score.png", image)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	if verifier.token != "access-token" || importer.ownerID != "user-id" {
		t.Fatalf("token = %q, owner = %q", verifier.token, importer.ownerID)
	}
	if !importer.imageExists || importer.sourceFile != "score.png" {
		t.Fatalf("image exists = %v, source = %q", importer.imageExists, importer.sourceFile)
	}
}

func TestImportScoreboardWithoutAuthenticationParsesWithoutSaving(t *testing.T) {
	expected := []byte(`{"date":"2026-07-25","result":"WIN","rows":[]}`)
	parser := &fakeScoreboardUseCase{result: expected}
	importer := &fakeImporter{}
	verifier := &fakeIdentityVerifier{}
	app := NewWithPersistence(
		parser,
		importer,
		verifier,
		1024*1024,
		ports.NopLogger{},
	)
	request := multipartRequest(t, "/v1/node-wars", "image", "score.png", pngBytes())

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, expected) {
		t.Fatalf("body = %s, want %s", body, expected)
	}
	if importer.called {
		t.Fatal("importer was called for an anonymous request")
	}
	if verifier.token != "" {
		t.Fatalf("identity verifier received token %q", verifier.token)
	}
}

func TestImportScoreboardRejectsMalformedAuthorization(t *testing.T) {
	parser := &fakeScoreboardUseCase{}
	importer := &fakeImporter{}
	verifier := &fakeIdentityVerifier{}
	app := NewWithPersistence(
		parser,
		importer,
		verifier,
		1024*1024,
		ports.NopLogger{},
	)
	request := httptest.NewRequest(http.MethodPost, "/v1/node-wars", nil)
	request.Header.Set("Authorization", "not-a-bearer-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusUnauthorized)
	}
	if importer.called {
		t.Fatal("importer was called with malformed authorization")
	}
}

func multipartRequest(
	t *testing.T,
	path string,
	fieldName string,
	filename string,
	content []byte,
) *http.Request {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(fieldName, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body.String()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func pngBytes() []byte {
	return append(
		[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		[]byte("test")...,
	)
}
