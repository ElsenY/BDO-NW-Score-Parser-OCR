package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type usernameExecutor struct {
	query string
	args  []any
	err   error
}

func (e *usernameExecutor) Exec(
	_ context.Context,
	query string,
	args ...any,
) (pgconn.CommandTag, error) {
	e.query = query
	e.args = args
	return pgconn.NewCommandTag("INSERT 0 1"), e.err
}

type stringRow struct {
	value string
	err   error
}

func (r stringRow) Scan(destinations ...any) error {
	if r.err != nil {
		return r.err
	}
	*(destinations[0].(*string)) = r.value
	return nil
}

func TestCreateUsernameInsertsPrivateMapping(t *testing.T) {
	executor := &usernameExecutor{}
	err := createUsername(
		context.Background(),
		executor,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"PlayerOne",
		"player@example.com",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(executor.query, "private.user_login_identifiers") ||
		len(executor.args) != 3 || executor.args[1] != "PlayerOne" {
		t.Fatalf("query = %q, args = %#v", executor.query, executor.args)
	}
}

func TestCreateUsernameMapsCaseInsensitiveConflict(t *testing.T) {
	executor := &usernameExecutor{err: &pgconn.PgError{
		Code:           "23505",
		ConstraintName: usernameUniqueIndex,
	}}
	err := createUsername(
		context.Background(),
		executor,
		"9c26861c-5379-44a8-a34a-9f23d2f5fda8",
		"PLAYERONE",
		"another@example.com",
	)
	if !errors.Is(err, ports.ErrUsernameUnavailable) {
		t.Fatalf("error = %v, want username unavailable", err)
	}
}

func TestEmailByUsernameUsesCaseInsensitiveIndexedExpression(t *testing.T) {
	queryer := &stubQueryer{row: stringRow{value: "player@example.com"}}
	email, err := emailByUsername(context.Background(), queryer, "PLAYERONE")
	if err != nil {
		t.Fatal(err)
	}
	if email != "player@example.com" ||
		!strings.Contains(queryer.query, "lower(username) = lower($1)") {
		t.Fatalf("email = %q, query = %q", email, queryer.query)
	}
}

func TestEmailByUsernameMapsMissingRow(t *testing.T) {
	queryer := &stubQueryer{row: stringRow{err: pgx.ErrNoRows}}
	_, err := emailByUsername(context.Background(), queryer, "missing")
	if !errors.Is(err, ports.ErrUsernameNotFound) {
		t.Fatalf("error = %v, want username not found", err)
	}
}
