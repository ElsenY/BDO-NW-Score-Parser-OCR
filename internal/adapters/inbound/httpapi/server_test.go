package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

type fakeImportJobs struct {
	job           domain.ImportJob
	jobs          []domain.ImportJob
	list          domain.ImportJobList
	enqueueErr    error
	getErr        error
	listErr       error
	found         bool
	called        bool
	enqueueCalls  int
	ownerID       string
	jobID         string
	limit         int
	sourceFile    string
	sourceFiles   []string
	requestID     string
	imageExists   bool
	cleanupCalled bool
	cleanupCalls  int
}

func (f *fakeImportJobs) Enqueue(
	_ context.Context,
	ownerID string,
	uploads []ports.ImportJobUpload,
) ([]domain.ImportJob, error) {
	f.called = true
	f.enqueueCalls++
	f.ownerID = ownerID
	for _, upload := range uploads {
		_, statErr := os.Stat(upload.ImagePath)
		f.imageExists = f.imageExists || statErr == nil
		f.sourceFile = upload.OriginalFilename
		f.sourceFiles = append(f.sourceFiles, upload.OriginalFilename)
		f.requestID = upload.RequestID
		if upload.Cleanup != nil {
			upload.Cleanup()
			f.cleanupCalled = true
			f.cleanupCalls++
		}
	}
	if f.enqueueErr != nil {
		return nil, f.enqueueErr
	}
	if len(f.jobs) > 0 {
		return f.jobs, nil
	}
	return []domain.ImportJob{f.job}, nil
}

func (f *fakeImportJobs) Get(
	_ context.Context,
	ownerID string,
	jobID string,
) (domain.ImportJob, error) {
	f.ownerID = ownerID
	f.jobID = jobID
	if f.getErr != nil {
		return domain.ImportJob{}, f.getErr
	}
	if !f.found {
		return domain.ImportJob{}, ports.ErrImportJobNotFound
	}
	return f.job, nil

}

func (f *fakeImportJobs) List(
	_ context.Context,
	ownerID string,
	limit int,
) (domain.ImportJobList, error) {
	f.ownerID = ownerID
	f.limit = limit
	return f.list, f.listErr
}

type fakeNodeWarReader struct {
	result     domain.NodeWarScores
	err        error
	listResult domain.NodeWarList
	listErr    error
	ownerID    string
	nodeWarID  string
}

func (f *fakeNodeWarReader) ListNodeWars(
	_ context.Context,
	ownerID string,
) (domain.NodeWarList, error) {
	f.ownerID = ownerID
	return f.listResult, f.listErr
}

func (f *fakeNodeWarReader) GetNodeWarScores(
	_ context.Context,
	ownerID string,
	nodeWarID string,
) (domain.NodeWarScores, error) {
	f.ownerID = ownerID
	f.nodeWarID = nodeWarID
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

func TestImportScoreboardAuthenticatesAndReturnsAcceptedJob(t *testing.T) {
	image := pngBytes()
	submittedAt := time.Date(2026, time.August, 11, 10, 0, 0, 0, time.UTC)
	jobs := &fakeImportJobs{job: domain.ImportJob{
		ID:          "job-id",
		Status:      domain.ImportJobQueued,
		SubmittedAt: submittedAt,
	}}
	verifier := &fakeIdentityVerifier{userID: "user-id"}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		verifier,
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := multipartRequest(t, "/v1/node-wars", "image", "../../score.png", image)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	var accepted struct {
		JobID     string                 `json:"job_id"`
		Status    domain.ImportJobStatus `json:"status"`
		StatusURL string                 `json:"status_url"`
	}
	if err := json.NewDecoder(response.Body).Decode(&accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.JobID != "job-id" || accepted.Status != domain.ImportJobQueued ||
		accepted.StatusURL != "/v1/node-wars/jobs/job-id" {
		t.Fatalf("accepted response = %+v", accepted)
	}
	if verifier.token != "access-token" || jobs.ownerID != "user-id" {
		t.Fatalf("token = %q, owner = %q", verifier.token, jobs.ownerID)
	}
	if !jobs.imageExists || jobs.sourceFile != "score.png" || !jobs.cleanupCalled {
		t.Fatalf(
			"image exists = %v, source = %q, cleanup = %v",
			jobs.imageExists,
			jobs.sourceFile,
			jobs.cleanupCalled,
		)
	}
}

func TestImportScoreboardsAcceptsAuthenticatedImageBatch(t *testing.T) {
	submittedAt := time.Date(2026, time.August, 12, 10, 0, 0, 0, time.UTC)
	jobs := &fakeImportJobs{jobs: []domain.ImportJob{
		{ID: "job-one", Status: domain.ImportJobQueued, SubmittedAt: submittedAt},
		{ID: "job-two", Status: domain.ImportJobQueued, SubmittedAt: submittedAt},
	}}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := multipartFilesRequest(
		t,
		"/v1/node-wars",
		"images",
		[]string{"first.png", "second.png"},
	)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	var accepted struct {
		Jobs  []acceptedImportJob `json:"jobs"`
		Count int                 `json:"count"`
	}
	if err := json.NewDecoder(response.Body).Decode(&accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.Count != 2 || len(accepted.Jobs) != 2 ||
		accepted.Jobs[0].JobID != "job-one" ||
		accepted.Jobs[1].JobID != "job-two" {
		t.Fatalf("accepted batch = %+v", accepted)
	}
	if jobs.enqueueCalls != 1 || jobs.cleanupCalls != 2 ||
		strings.Join(jobs.sourceFiles, ",") != "first.png,second.png" {
		t.Fatalf(
			"enqueue calls = %d, cleanup calls = %d, sources = %v",
			jobs.enqueueCalls,
			jobs.cleanupCalls,
			jobs.sourceFiles,
		)
	}
}

func TestImportScoreboardReturnsServerErrorWhenJobsCannotBeCreated(t *testing.T) {
	jobs := &fakeImportJobs{enqueueErr: errors.New("database unavailable")}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := multipartRequest(t, "/v1/node-wars", "image", "score.png", pngBytes())
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf(
			"status = %d, want %d",
			response.StatusCode,
			http.StatusInternalServerError,
		)
	}
	if !jobs.cleanupCalled {
		t.Fatal("staged upload was not cleaned after job creation failed")
	}
}

func TestImportScoreboardsRejectsBatchWithoutAuthentication(t *testing.T) {
	jobs := &fakeImportJobs{}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		&fakeIdentityVerifier{},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := multipartFilesRequest(
		t,
		"/v1/node-wars",
		"images",
		[]string{"first.png", "second.png"},
	)

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
	if jobs.called {
		t.Fatal("anonymous batch queued import jobs")
	}
}

func TestImportScoreboardsEnforcesBatchLimit(t *testing.T) {
	jobs := &fakeImportJobs{}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		1,
		ports.NopLogger{},
	)
	request := multipartFilesRequest(
		t,
		"/v1/node-wars",
		"images",
		[]string{"first.png", "second.png"},
	)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
	if jobs.called {
		t.Fatal("over-limit batch queued import jobs")
	}
}

func TestImportScoreboardWithoutAuthenticationParsesWithoutSaving(t *testing.T) {
	expected := []byte(`{"date":"2026-07-25","result":"WIN","rows":[]}`)
	parser := &fakeScoreboardUseCase{result: expected}
	jobs := &fakeImportJobs{}
	verifier := &fakeIdentityVerifier{}
	app := NewWithPersistence(
		parser,
		jobs,
		&fakeNodeWarReader{},
		verifier,
		1024*1024,
		10,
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
	if jobs.called {
		t.Fatal("import job was queued for an anonymous request")
	}
	if verifier.token != "" {
		t.Fatalf("identity verifier received token %q", verifier.token)
	}
}

func TestImportScoreboardRejectsMalformedAuthorization(t *testing.T) {
	jobs := &fakeImportJobs{}
	verifier := &fakeIdentityVerifier{}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		verifier,
		1024*1024,
		10,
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
	if jobs.called {
		t.Fatal("import job was queued with malformed authorization")
	}
}

func TestGetImportJobReturnsOwnerScopedStatus(t *testing.T) {
	completedAt := time.Date(2026, time.August, 11, 10, 5, 0, 0, time.UTC)
	result := domain.ImportedNodeWar{ID: "war-id", PlayerCount: 15}
	jobs := &fakeImportJobs{
		found: true,
		job: domain.ImportJob{
			ID:         "job-id",
			Status:     domain.ImportJobCompleted,
			FinishedAt: &completedAt,
			Result:     &result,
		},
	}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := httptest.NewRequest(http.MethodGet, "/v1/node-wars/jobs/job-id", nil)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	var job domain.ImportJob
	if err := json.NewDecoder(response.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	if job.Status != domain.ImportJobCompleted || job.Result == nil ||
		job.Result.ID != "war-id" {
		t.Fatalf("job = %+v", job)
	}
	if jobs.ownerID != "user-id" || jobs.jobID != "job-id" {
		t.Fatalf("owner = %q, job = %q", jobs.ownerID, jobs.jobID)
	}
}

func TestGetImportJobReturnsNotFoundForUnknownOrUnownedJob(t *testing.T) {
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		&fakeImportJobs{},
		&fakeNodeWarReader{},
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := httptest.NewRequest(http.MethodGet, "/v1/node-wars/jobs/other-job", nil)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusNotFound)
	}
}

func TestListImportJobsReturnsAuthenticatedUsersImages(t *testing.T) {
	jobs := &fakeImportJobs{list: domain.ImportJobList{
		Jobs: []domain.ImportJob{{
			ID:               "job-id",
			OriginalFilename: "original score.png",
			Status:           domain.ImportJobProcessing,
		}},
		Count: 1,
	}}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		jobs,
		&fakeNodeWarReader{},
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := httptest.NewRequest(
		http.MethodGet,
		"/v1/node-wars/jobs?limit=25",
		nil,
	)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	var list domain.ImportJobList
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if list.Count != 1 || list.Jobs[0].OriginalFilename != "original score.png" {
		t.Fatalf("job list = %+v", list)
	}
	if jobs.ownerID != "user-id" || jobs.limit != 25 {
		t.Fatalf("owner = %q, limit = %d", jobs.ownerID, jobs.limit)
	}
}

func TestGetNodeWarScoresReturnsOwnedPlayers(t *testing.T) {
	reader := &fakeNodeWarReader{result: domain.NodeWarScores{
		ID:      "war-id",
		Players: []domain.NodeWarPlayerScore{{FamilyName: "นักรบไทย"}},
	}}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		&fakeImportJobs{},
		reader,
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := httptest.NewRequest(http.MethodGet, "/v1/node-wars/war-id", nil)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	var scores domain.NodeWarScores
	if err := json.NewDecoder(response.Body).Decode(&scores); err != nil {
		t.Fatal(err)
	}
	if len(scores.Players) != 1 || scores.Players[0].FamilyName != "นักรบไทย" {
		t.Fatalf("scores = %+v", scores)
	}
	if reader.ownerID != "user-id" || reader.nodeWarID != "war-id" {
		t.Fatalf("owner = %q, node war = %q", reader.ownerID, reader.nodeWarID)
	}
}

func TestListNodeWarsReturnsAuthenticatedUsersUploads(t *testing.T) {
	warDate := "2026-08-10"
	result := "WIN"
	reader := &fakeNodeWarReader{listResult: domain.NodeWarList{
		NodeWars: []domain.NodeWarSummary{{
			ID:          "war-id",
			WarDate:     &warDate,
			Result:      &result,
			PlayerCount: 15,
		}},
		Count: 1,
	}}
	app := NewWithPersistence(
		&fakeScoreboardUseCase{},
		&fakeImportJobs{},
		reader,
		&fakeIdentityVerifier{userID: "user-id"},
		1024*1024,
		10,
		ports.NopLogger{},
	)
	request := httptest.NewRequest(http.MethodGet, "/v1/node-wars", nil)
	request.Header.Set("Authorization", "Bearer access-token")

	response, err := app.Test(request, -1)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("status = %d, body = %s", response.StatusCode, body)
	}
	var list domain.NodeWarList
	if err := json.NewDecoder(response.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if list.Count != 1 || len(list.NodeWars) != 1 ||
		list.NodeWars[0].ID != "war-id" {
		t.Fatalf("node war list = %+v", list)
	}
	if reader.ownerID != "user-id" {
		t.Fatalf("owner = %q", reader.ownerID)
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

func multipartFilesRequest(
	t *testing.T,
	path string,
	fieldName string,
	filenames []string,
) *http.Request {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, filename := range filenames {
		part, err := writer.CreateFormFile(fieldName, filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(pngBytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func pngBytes() []byte {
	return append(
		[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		[]byte("test")...,
	)
}

func TestSafeOriginalFilenameRemovesPathsAndControlCharacters(t *testing.T) {
	filename := safeOriginalFilename("C:\\uploads\\score\nboard.png")
	if filename != "scoreboard.png" {
		t.Fatalf("filename = %q, want %q", filename, "scoreboard.png")
	}
}
