package postgres

import (
	"context"
	"errors"
	"fmt"

	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const usernameUniqueIndex = "user_login_username_lower_unique"

type commandExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func createUsername(
	ctx context.Context,
	database commandExecutor,
	userID string,
	username string,
	email string,
) error {
	userUUID, err := postgresUUID(userID)
	if err != nil {
		return err
	}
	_, err = database.Exec(
		ctx,
		`insert into private.user_login_identifiers (user_id, username, email)
		values ($1, $2, $3)`,
		userUUID,
		username,
		email,
	)
	if err == nil {
		return nil
	}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) &&
		postgresError.Code == "23505" &&
		postgresError.ConstraintName == usernameUniqueIndex {
		return ports.ErrUsernameUnavailable
	}
	return fmt.Errorf("create username mapping: %w", err)
}

func emailByUsername(
	ctx context.Context,
	database rowQueryer,
	username string,
) (string, error) {
	var email string
	err := database.QueryRow(
		ctx,
		`select email
		from private.user_login_identifiers
		where lower(username) = lower($1)`,
		username,
	).Scan(&email)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ports.ErrUsernameNotFound
	}
	if err != nil {
		return "", fmt.Errorf("find username mapping: %w", err)
	}
	return email, nil
}
