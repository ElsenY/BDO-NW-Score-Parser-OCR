package ports

import (
	"context"
	"errors"

	"bdo-node-war-score-parser/internal/core/domain"
)

var ErrInvalidAuthInput = errors.New("invalid authentication input")
var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrInvalidRefreshToken = errors.New("invalid refresh token")
var ErrUsernameUnavailable = errors.New("username unavailable")
var ErrRegistrationRejected = errors.New("registration rejected")
var ErrAuthUnavailable = errors.New("authentication service unavailable")
var ErrUsernameNotFound = errors.New("username not found")

type UsernameRepository interface {
	CreateUsername(
		ctx context.Context,
		userID string,
		username string,
		email string,
	) error
	EmailByUsername(ctx context.Context, username string) (string, error)
}

type AuthProvider interface {
	SignUp(
		ctx context.Context,
		email string,
		password string,
	) (userID string, session *domain.AuthSession, confirmationRequired bool, err error)
	SignIn(
		ctx context.Context,
		email string,
		password string,
	) (domain.AuthSession, error)
	RefreshSession(
		ctx context.Context,
		refreshToken string,
	) (domain.AuthSession, error)
	DeleteUser(ctx context.Context, userID string) error
}

type AuthUseCase interface {
	Register(
		ctx context.Context,
		email string,
		username string,
		password string,
	) (domain.RegistrationResult, error)
	Login(
		ctx context.Context,
		username string,
		password string,
	) (domain.AuthSession, error)
	Refresh(
		ctx context.Context,
		refreshToken string,
	) (domain.AuthSession, error)
}
