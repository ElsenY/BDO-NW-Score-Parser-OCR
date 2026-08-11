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
	rows       []pgx.Row
	queries    []string
	executions []string
	committed  bool
	rolledBack bool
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
	_ ...any,
) (pgconn.CommandTag, error) {
	t.executions = append(t.executions, query)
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
