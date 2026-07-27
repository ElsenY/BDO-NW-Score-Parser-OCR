package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeOCRRunner struct {
	result    []byte
	err       error
	received  []byte
	imageName string
}

func (r *fakeOCRRunner) parse(_ context.Context, imagePath string) ([]byte, error) {
	content, err := os.ReadFile(imagePath)
	if err != nil {
		return nil, err
	}
	r.received = content
	r.imageName = filepath.Base(imagePath)
	return r.result, r.err
}

func TestParseScoreboardReturnsOCRJSON(t *testing.T) {
	image := append(
		[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		[]byte("test image bytes")...,
	)
	expected := []byte(`{"date":"2026-07-25","result":"WIN","rows":[]}`)
	runner := &fakeOCRRunner{result: expected}
	app := newApp(runner, 1024*1024, time.Second)

	request := multipartRequest(t, "/v1/parse", "image", "../../score board.jpg", image)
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
	if !bytes.Equal(runner.received, image) {
		t.Fatalf("runner received different image bytes")
	}
	if runner.imageName != "score_board.png" {
		t.Fatalf("image name = %q, want %q", runner.imageName, "score_board.png")
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("Content-Type = %q", contentType)
	}
}

func TestParseScoreboardRequiresImageField(t *testing.T) {
	app := newApp(&fakeOCRRunner{}, 1024*1024, time.Second)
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
	app := newApp(&fakeOCRRunner{}, 1024*1024, time.Second)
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
	app := newApp(&fakeOCRRunner{}, 1024*1024, time.Second)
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
	runner := &fakeOCRRunner{
		err: &ocrProcessError{err: errors.New("exit status 1"), output: "anchor not found"},
	}
	app := newApp(runner, 1024*1024, time.Second)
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
	app := newApp(&fakeOCRRunner{}, 1024*1024, time.Second)
	response, err := app.Test(httptest.NewRequest(http.MethodGet, "/healthz", nil), -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusOK)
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
