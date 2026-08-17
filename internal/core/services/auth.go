package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	corehelper "bdo-node-war-score-parser/internal/core/helper"
	"bdo-node-war-score-parser/internal/core/ports"
)

type Auth struct {
	usernames      ports.UsernameRepository
	provider       ports.AuthProvider
	cleanupTimeout time.Duration
	logger         ports.Logger
}

var _ ports.AuthUseCase = (*Auth)(nil)

func NewAuth(
	usernames ports.UsernameRepository,
	provider ports.AuthProvider,
	cleanupTimeout time.Duration,
	logger ports.Logger,
) *Auth {
	if cleanupTimeout <= 0 {
		cleanupTimeout = 10 * time.Second
	}
	if logger == nil {
		logger = ports.NopLogger{}
	}
	return &Auth{
		usernames:      usernames,
		provider:       provider,
		cleanupTimeout: cleanupTimeout,
		logger:         logger,
	}
}

func (a *Auth) Register(
	ctx context.Context,
	email string,
	username string,
	password string,
) (domain.RegistrationResult, error) {
	email, valid := corehelper.ValidateEmail(email)
	if !valid {
		return domain.RegistrationResult{}, ports.ErrInvalidAuthInput
	}
	username, valid = corehelper.ValidateUsername(username)
	if !valid {
		return domain.RegistrationResult{}, ports.ErrInvalidAuthInput
	}
	if !corehelper.ValidatePassword(password) {
		return domain.RegistrationResult{}, ports.ErrInvalidAuthInput
	}

	userID, session, confirmationRequired, err := a.provider.SignUp(
		ctx,
		email,
		password,
	)
	if err != nil {
		return domain.RegistrationResult{}, err
	}
	if err := a.usernames.CreateUsername(ctx, userID, username, email); err != nil {
		cleanupContext, cancel := context.WithTimeout(
			context.WithoutCancel(ctx),
			a.cleanupTimeout,
		)
		cleanupErr := a.provider.DeleteUser(cleanupContext, userID)
		cancel()
		if cleanupErr != nil {
			a.logger.Errorw(
				"registration compensation failed",
				"request_id", ports.RequestID(ctx),
				"user_id", userID,
				"error", cleanupErr,
			)
			return domain.RegistrationResult{}, fmt.Errorf(
				"%w: remove incomplete registration",
				ports.ErrAuthUnavailable,
			)
		}
		if errors.Is(err, ports.ErrUsernameUnavailable) {
			return domain.RegistrationResult{}, ports.ErrUsernameUnavailable
		}
		return domain.RegistrationResult{}, fmt.Errorf(
			"%w: save username mapping",
			ports.ErrAuthUnavailable,
		)
	}
	return domain.RegistrationResult{
		Session:              session,
		ConfirmationRequired: confirmationRequired,
	}, nil
}

func (a *Auth) Login(
	ctx context.Context,
	username string,
	password string,
) (domain.AuthSession, error) {
	username, valid := corehelper.ValidateUsername(username)
	if !valid {
		return domain.AuthSession{}, ports.ErrInvalidAuthInput
	}
	if !corehelper.ValidatePassword(password) {
		return domain.AuthSession{}, ports.ErrInvalidCredentials
	}
	email, err := a.usernames.EmailByUsername(ctx, username)
	if errors.Is(err, ports.ErrUsernameNotFound) {
		return domain.AuthSession{}, ports.ErrInvalidCredentials
	}
	if err != nil {
		return domain.AuthSession{}, fmt.Errorf(
			"%w: resolve username",
			ports.ErrAuthUnavailable,
		)
	}
	session, err := a.provider.SignIn(ctx, email, password)
	if err != nil {
		return domain.AuthSession{}, err
	}
	return session, nil
}

func (a *Auth) Refresh(
	ctx context.Context,
	refreshToken string,
) (domain.AuthSession, error) {
	if !corehelper.ValidateRefreshToken(refreshToken) {
		return domain.AuthSession{}, ports.ErrInvalidAuthInput
	}
	return a.provider.RefreshSession(ctx, refreshToken)
}
