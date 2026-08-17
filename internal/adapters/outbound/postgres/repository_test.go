package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type stubPool struct {
	transaction pgx.Tx
}

type stubQueryer struct {
	row   pgx.Row
	query string
	args  []any
}

type stubExecutor struct {
	query string
	args  []any
	tag   pgconn.CommandTag
	err   error
}

func (e *stubExecutor) Exec(
	_ context.Context,
	query string,
	args ...any,
) (pgconn.CommandTag, error) {
	e.query = query
	e.args = args
	return e.tag, e.err
}

func (q *stubQueryer) QueryRow(
	_ context.Context,
	query string,
	args ...any,
) pgx.Row {
	q.query = query
	q.args = args
	return q.row
}

func (p stubPool) BeginTx(
	_ context.Context,
	_ pgx.TxOptions,
) (pgx.Tx, error) {
	return p.transaction, nil
}

type stubTransaction struct {
	pgx.Tx
	rows          []pgx.Row
	queries       []string
	executions    []string
	executionArgs [][]any
	execTags      []pgconn.CommandTag
	execErrors    []error
	committed     bool
	rolledBack    bool
}

func (t *stubTransaction) QueryRow(
	_ context.Context,
	query string,
	_ ...any,
) pgx.Row {
	t.queries = append(t.queries, query)
	row := t.rows[0]
	t.rows = t.rows[1:]
	return row
}

func (t *stubTransaction) Exec(
	_ context.Context,
	query string,
	args ...any,
) (pgconn.CommandTag, error) {
	t.executions = append(t.executions, query)
	t.executionArgs = append(t.executionArgs, args)
	if len(t.execErrors) > 0 {
		err := t.execErrors[0]
		t.execErrors = t.execErrors[1:]
		if err != nil {
			return pgconn.CommandTag{}, err
		}
	}
	if len(t.execTags) > 0 {
		tag := t.execTags[0]
		t.execTags = t.execTags[1:]
		return tag, nil
	}
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (t *stubTransaction) Commit(_ context.Context) error {
	t.committed = true
	return nil
}

func (t *stubTransaction) Rollback(_ context.Context) error {
	t.rolledBack = true
	return nil
}

type stubRow struct {
	id  pgtype.UUID
	err error
}

type jsonStubRow struct {
	payload []byte
	err     error
}

func (r jsonStubRow) Scan(destinations ...any) error {
	if r.err != nil {
		return r.err
	}
	*(destinations[0].(*[]byte)) = append([]byte(nil), r.payload...)
	return nil
}

func (r stubRow) Scan(destinations ...any) error {
	if r.err != nil {
		return r.err
	}
	*(destinations[0].(*pgtype.UUID)) = r.id
	return nil
}

func TestPostgresUUIDRoundTrip(t *testing.T) {
	const expected = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"
	value, err := postgresUUID(expected)
	if err != nil {
		t.Fatal(err)
	}
	if value.String() != expected {
		t.Fatalf("UUID = %q", value.String())
	}
}

func TestCreateReusesExistingDateAndInsertsPlayersConflictSafely(t *testing.T) {
	const ownerID = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"
	const nodeWarID = "04c80cd2-5c3f-460b-b58c-b38de2477ec2"
	id, err := postgresUUID(nodeWarID)
	if err != nil {
		t.Fatal(err)
	}
	transaction := &stubTransaction{rows: []pgx.Row{
		stubRow{err: pgx.ErrNoRows},
		stubRow{id: id},
	}}
	warDate := time.Date(2026, time.August, 9, 0, 0, 0, 0, time.UTC)

	createdID, err := create(
		context.Background(),
		stubPool{transaction: transaction},
		ownerID,
		domain.NodeWar{WarDate: &warDate, Players: []domain.NodeWarPlayer{
			{FamilyName: "ExistingPlayer"},
			{FamilyName: "NewPlayer"},
		}},
	)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if createdID != nodeWarID {
		t.Fatalf("node war ID = %q, want %q", createdID, nodeWarID)
	}
	if len(transaction.queries) != 2 {
		t.Fatalf("query count = %d, want 2", len(transaction.queries))
	}
	if !strings.Contains(transaction.queries[0], "on conflict (war_date) do nothing") {
		t.Fatalf("node war insert is not conflict-safe: %s", transaction.queries[0])
	}
	if len(transaction.executions) != 2 {
		t.Fatalf("player insert count = %d, want 2", len(transaction.executions))
	}
	for _, query := range transaction.executions {
		if !strings.Contains(
			query,
			"on conflict (node_war_id, family_name) do nothing",
		) {
			t.Fatalf("player insert is not conflict-safe: %s", query)
		}
	}
	if !transaction.committed {
		t.Fatal("transaction was not committed")
	}
}

func TestCreateRejectsExistingDateOwnedByAnotherUser(t *testing.T) {
	transaction := &stubTransaction{rows: []pgx.Row{
		stubRow{err: pgx.ErrNoRows},
		stubRow{err: pgx.ErrNoRows},
	}}
	warDate := time.Date(2026, time.August, 9, 0, 0, 0, 0, time.UTC)

	_, err := create(
		context.Background(),
		stubPool{transaction: transaction},
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		domain.NodeWar{WarDate: &warDate},
	)
	if err == nil || !strings.Contains(err.Error(), "another user") {
		t.Fatalf("error = %v, want ownership error", err)
	}
	if transaction.committed {
		t.Fatal("transaction was committed")
	}
	if !transaction.rolledBack {
		t.Fatal("transaction was not rolled back")
	}
}

func TestListByOwnerReturnsSummaries(t *testing.T) {
	const ownerID = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"
	database := &stubQueryer{row: jsonStubRow{payload: []byte(`[{
		"id":"04c80cd2-5c3f-460b-b58c-b38de2477ec2",
		"war_date":"2026-08-10",
		"result":"WIN",
		"source_file":"score.png",
		"warnings":["ambiguous_family_names"],
		"player_count":15,
		"created_at":"2026-08-10T14:00:00Z"
	}]`)}}

	list, err := listByOwner(context.Background(), database, ownerID)
	if err != nil {
		t.Fatalf("list node wars failed: %v", err)
	}
	if list.Count != 1 || len(list.NodeWars) != 1 {
		t.Fatalf("list = %+v", list)
	}
	if list.NodeWars[0].PlayerCount != 15 || !list.NodeWars[0].NeedsReview {
		t.Fatalf("summary = %+v", list.NodeWars[0])
	}
	if !strings.Contains(database.query, "nw.user_id = $1") || len(database.args) != 1 {
		t.Fatalf("query is not owner-scoped: %s, args = %v", database.query, database.args)
	}
}

func TestListByOwnerReturnsEmptyArray(t *testing.T) {
	database := &stubQueryer{row: jsonStubRow{payload: []byte(`[]`)}}
	list, err := listByOwner(
		context.Background(),
		database,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
	)
	if err != nil {
		t.Fatalf("list node wars failed: %v", err)
	}
	if list.Count != 0 || list.NodeWars == nil || len(list.NodeWars) != 0 {
		t.Fatalf("list = %+v", list)
	}
}

func TestGetByIDReturnsOwnedNodeWarScores(t *testing.T) {
	const ownerID = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"
	const nodeWarID = "04c80cd2-5c3f-460b-b58c-b38de2477ec2"
	database := &stubQueryer{row: jsonStubRow{payload: []byte(`{
		"id":"04c80cd2-5c3f-460b-b58c-b38de2477ec2",
		"war_date":"2026-08-10",
		"result":"WIN",
		"source_file":"score.png",
		"raw_date_text":"2026-8-10 Victory",
		"ocr_metadata":{"schema_version":1,"warnings":["ambiguous_family_names"]},
		"created_at":"2026-08-10T14:00:00Z",
		"players":[{
			"id":"8cae17c7-0a57-4991-bfb2-04bdf7a7134a",
			"family_name":"นักรบไทย",
			"enemy_kill":3,
			"created_at":"2026-08-10T14:00:01Z"
		}]
	}`)}}

	scores, err := getByID(context.Background(), database, ownerID, nodeWarID)
	if err != nil {
		t.Fatalf("get scores failed: %v", err)
	}
	if scores.ID != nodeWarID || len(scores.Players) != 1 {
		t.Fatalf("scores = %+v", scores)
	}
	if scores.Players[0].FamilyName != "นักรบไทย" ||
		scores.Players[0].EnemyKill == nil ||
		*scores.Players[0].EnemyKill != 3 {
		t.Fatalf("player = %+v", scores.Players[0])
	}
	if !scores.NeedsReview {
		t.Fatal("warning should mark node war as needing review")
	}
	if !strings.Contains(database.query, "nw.user_id = $2") || len(database.args) != 2 {
		t.Fatalf("query is not owner-scoped: %s, args = %v", database.query, database.args)
	}
}

func TestGetByIDHidesMissingOrUnownedNodeWar(t *testing.T) {
	database := &stubQueryer{row: jsonStubRow{err: pgx.ErrNoRows}}
	_, err := getByID(
		context.Background(),
		database,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"04c80cd2-5c3f-460b-b58c-b38de2477ec2",
	)
	if !errors.Is(err, ports.ErrNodeWarNotFound) {
		t.Fatalf("error = %v, want node war not found", err)
	}
}

func TestCreateImportJobsCreatesBatchInOneTransaction(t *testing.T) {
	transaction := &stubTransaction{rows: []pgx.Row{
		jsonStubRow{payload: []byte(`{
			"job_id":"3c26b154-fe51-474e-8b30-e48d84e56e3e",
			"original_filename":"first.png",
			"status":"queued",
			"submitted_at":"2026-08-17T10:00:00Z",
			"updated_at":"2026-08-17T10:00:00Z"
		}`)},
		jsonStubRow{payload: []byte(`{
			"job_id":"40700a9b-97ee-4d7e-9ac4-086693c315b9",
			"original_filename":"second.png",
			"status":"queued",
			"submitted_at":"2026-08-17T10:00:00Z",
			"updated_at":"2026-08-17T10:00:00Z"
		}`)},
	}}
	jobs, err := createImportJobs(
		context.Background(),
		stubPool{transaction: transaction},
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		[]string{"first.png", "second.png"},
	)
	if err != nil {
		t.Fatalf("create jobs failed: %v", err)
	}
	if len(jobs) != 2 || jobs[0].OriginalFilename != "first.png" ||
		jobs[1].OriginalFilename != "second.png" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if len(transaction.queries) != 2 || !transaction.committed {
		t.Fatalf(
			"query count = %d, committed = %v",
			len(transaction.queries),
			transaction.committed,
		)
	}
}

func TestGetImportJobReturnsCompletedResult(t *testing.T) {
	database := &stubQueryer{row: jsonStubRow{payload: []byte(`{
		"job_id":"3c26b154-fe51-474e-8b30-e48d84e56e3e",
		"original_filename":"score.png",
		"status":"completed",
		"submitted_at":"2026-08-17T10:00:00Z",
		"started_at":"2026-08-17T10:00:01Z",
		"finished_at":"2026-08-17T10:02:00Z",
		"updated_at":"2026-08-17T10:02:00Z",
		"result":{
			"id":"04c80cd2-5c3f-460b-b58c-b38de2477ec2",
			"war_date":"2026-08-16",
			"result":"WIN",
			"needs_review":false,
			"player_count":15
		},
		"error":null
	}`)}}
	job, err := getImportJob(
		context.Background(),
		database,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"3c26b154-fe51-474e-8b30-e48d84e56e3e",
	)
	if err != nil {
		t.Fatalf("get job failed: %v", err)
	}
	if job.Status != domain.ImportJobCompleted || job.Result == nil ||
		job.Result.PlayerCount != 15 {
		t.Fatalf("job = %+v", job)
	}
	if !strings.Contains(database.query, "job.user_id = $2") ||
		len(database.args) != 2 {
		t.Fatalf("query is not owner-scoped: %s", database.query)
	}
}

func TestGetImportJobHidesInvalidOrUnownedJob(t *testing.T) {
	database := &stubQueryer{row: jsonStubRow{err: pgx.ErrNoRows}}
	_, err := getImportJob(
		context.Background(),
		database,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"3c26b154-fe51-474e-8b30-e48d84e56e3e",
	)
	if !errors.Is(err, ports.ErrImportJobNotFound) {
		t.Fatalf("error = %v, want import job not found", err)
	}
}

func TestListImportJobsReturnsPersistentStatuses(t *testing.T) {
	database := &stubQueryer{row: jsonStubRow{payload: []byte(`[{
		"job_id":"3c26b154-fe51-474e-8b30-e48d84e56e3e",
		"original_filename":"score.png",
		"status":"processing",
		"submitted_at":"2026-08-17T10:00:00Z",
		"started_at":"2026-08-17T10:00:01Z",
		"updated_at":"2026-08-17T10:00:01Z"
	}]`)}}
	list, err := listImportJobs(
		context.Background(),
		database,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		50,
	)
	if err != nil {
		t.Fatalf("list jobs failed: %v", err)
	}
	if list.Count != 1 || len(list.Jobs) != 1 ||
		list.Jobs[0].Status != domain.ImportJobProcessing {
		t.Fatalf("list = %+v", list)
	}
	if !strings.Contains(database.query, "job.user_id = $1") ||
		len(database.args) != 2 || database.args[1] != 50 {
		t.Fatalf("query or args = %s, %v", database.query, database.args)
	}
}

func TestCompleteImportUpdatesJobInNodeWarTransaction(t *testing.T) {
	nodeWarUUID, err := postgresUUID("04c80cd2-5c3f-460b-b58c-b38de2477ec2")
	if err != nil {
		t.Fatal(err)
	}
	transaction := &stubTransaction{rows: []pgx.Row{stubRow{id: nodeWarUUID}}}
	createdID, err := completeImport(
		context.Background(),
		stubPool{transaction: transaction},
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"3c26b154-fe51-474e-8b30-e48d84e56e3e",
		domain.NodeWar{},
	)
	if err != nil {
		t.Fatalf("complete import failed: %v", err)
	}
	if createdID != nodeWarUUID.String() || !transaction.committed ||
		len(transaction.executions) != 1 ||
		!strings.Contains(transaction.executions[0], "status = 'completed'") {
		t.Fatalf(
			"id = %q, committed = %v, executions = %v",
			createdID,
			transaction.committed,
			transaction.executions,
		)
	}
}

func TestCompleteImportRollsBackWhenJobIsNotProcessing(t *testing.T) {
	nodeWarUUID, err := postgresUUID("04c80cd2-5c3f-460b-b58c-b38de2477ec2")
	if err != nil {
		t.Fatal(err)
	}
	transaction := &stubTransaction{
		rows:     []pgx.Row{stubRow{id: nodeWarUUID}},
		execTags: []pgconn.CommandTag{pgconn.NewCommandTag("UPDATE 0")},
	}
	_, err = completeImport(
		context.Background(),
		stubPool{transaction: transaction},
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"3c26b154-fe51-474e-8b30-e48d84e56e3e",
		domain.NodeWar{},
	)
	if !errors.Is(err, ports.ErrImportJobStateConflict) {
		t.Fatalf("error = %v, want state conflict", err)
	}
	if transaction.committed || !transaction.rolledBack {
		t.Fatalf(
			"committed = %v, rolled back = %v",
			transaction.committed,
			transaction.rolledBack,
		)
	}
}

func TestImportJobStateTransitionsAreConditionalAndOwnerScoped(t *testing.T) {
	const ownerID = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"
	const jobID = "3c26b154-fe51-474e-8b30-e48d84e56e3e"
	processing := &stubExecutor{tag: pgconn.NewCommandTag("UPDATE 1")}
	if err := markImportJobProcessing(
		context.Background(),
		processing,
		ownerID,
		jobID,
	); err != nil {
		t.Fatalf("mark processing failed: %v", err)
	}
	if !strings.Contains(processing.query, "user_id = $2") ||
		!strings.Contains(processing.query, "status = 'queued'") {
		t.Fatalf("processing query is not guarded: %s", processing.query)
	}

	failed := &stubExecutor{tag: pgconn.NewCommandTag("UPDATE 1")}
	if err := markImportJobFailed(
		context.Background(),
		failed,
		ownerID,
		jobID,
		domain.ImportJobFailure{Code: "ocr_timeout", Message: "timed out"},
	); err != nil {
		t.Fatalf("mark failed failed: %v", err)
	}
	if !strings.Contains(failed.query, "user_id = $4") ||
		!strings.Contains(failed.query, "status in ('queued', 'processing')") {
		t.Fatalf("failure query is not guarded: %s", failed.query)
	}
}

func TestImportJobStateTransitionReportsConflict(t *testing.T) {
	executor := &stubExecutor{tag: pgconn.NewCommandTag("UPDATE 0")}
	err := markImportJobProcessing(
		context.Background(),
		executor,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"3c26b154-fe51-474e-8b30-e48d84e56e3e",
	)
	if !errors.Is(err, ports.ErrImportJobStateConflict) {
		t.Fatalf("error = %v, want state conflict", err)
	}
}

func TestFailInterruptedImportJobsUpdatesEveryActiveJob(t *testing.T) {
	executor := &stubExecutor{tag: pgconn.NewCommandTag("UPDATE 2")}
	count, err := failInterruptedImportJobs(context.Background(), executor)
	if err != nil {
		t.Fatalf("fail interrupted jobs failed: %v", err)
	}
	if count != 2 || len(executor.args) != 0 ||
		!strings.Contains(executor.query, "status in ('queued', 'processing')") {
		t.Fatalf("count = %d, args = %v", count, executor.args)
	}
}
