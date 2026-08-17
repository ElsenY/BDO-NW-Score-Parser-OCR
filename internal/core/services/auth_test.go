package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
)

const authTestUserID = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"

type fakeUsernameRepository struct {
	email           string
	lookupErr       error
	createErr       error
	createdUserID   string
	createdUsername string
	createdEmail    string
	lookupUsername  string
}

func (r *fakeUsernameRepository) CreateUsername(
	_ context.Context,
	userID string,
	username string,
	email string,
) error {
	r.createdUserID = userID
	r.createdUsername = username
	r.createdEmail = email
	return r.createErr
}

func (r *fakeUsernameRepository) EmailByUsername(
	_ context.Context,
	username string,
) (string, error) {
	r.lookupUsername = username
	return r.email, r.lookupErr
}

type fakeAuthProvider struct {
	userID         string
	signupSession  *domain.AuthSession
	confirmation   bool
	signupErr      error
	signinSession  domain.AuthSession
	signinErr      error
	refreshSession domain.AuthSession
	refreshErr     error
	deleteErr      error
	signinEmail    string
	signinPassword string
	deletedUserID  string
	refreshToken   string
}

func (p *fakeAuthProvider) SignUp(
	_ context.Context,
	_ string,
	_ string,
) (string, *domain.AuthSession, bool, error) {
	return p.userID, p.signupSession, p.confirmation, p.signupErr
}

func (p *fakeAuthProvider) SignIn(
	_ context.Context,
	email string,
	password string,
) (domain.AuthSession, error) {
	p.signinEmail = email
	p.signinPassword = password
	return p.signinSession, p.signinErr
}

func (p *fakeAuthProvider) RefreshSession(
	_ context.Context,
	refreshToken string,
) (domain.AuthSession, error) {
	p.refreshToken = refreshToken
	return p.refreshSession, p.refreshErr
}

func (p *fakeAuthProvider) DeleteUser(_ context.Context, userID string) error {
	p.deletedUserID = userID
	return p.deleteErr
}

func TestAuthRegisterCreatesUsernameMapping(t *testing.T) {
	repository := &fakeUsernameRepository{}
	provider := &fakeAuthProvider{userID: authTestUserID, confirmation: true}
	service := NewAuth(repository, provider, time.Second, ports.NopLogger{})
	result, err := service.Register(
		context.Background(),
		"PLAYER@EXAMPLE.COM",
		" PlayerOne ",
		"password123",
	)
	if err != nil {
		t.Fatal(err)
	}
	if !result.ConfirmationRequired || repository.createdUserID != authTestUserID ||
		repository.createdUsername != "PlayerOne" || repository.createdEmail != "player@example.com" {
		t.Fatalf("result = %#v, repository = %#v", result, repository)
	}
}

func TestAuthRegisterDeletesNewUserWhenUsernameConflicts(t *testing.T) {
	repository := &fakeUsernameRepository{createErr: ports.ErrUsernameUnavailable}
	provider := &fakeAuthProvider{userID: authTestUserID}
	service := NewAuth(repository, provider, time.Second, ports.NopLogger{})
	_, err := service.Register(
		context.Background(),
		"player@example.com",
		"PlayerOne",
		"password123",
	)
	if !errors.Is(err, ports.ErrUsernameUnavailable) || provider.deletedUserID != authTestUserID {
		t.Fatalf("error = %v, deleted user = %q", err, provider.deletedUserID)
	}
}

func TestAuthRegisterReturnsUnavailableWhenCompensationFails(t *testing.T) {
	repository := &fakeUsernameRepository{createErr: errors.New("database unavailable")}
	provider := &fakeAuthProvider{userID: authTestUserID, deleteErr: errors.New("delete failed")}
	service := NewAuth(repository, provider, time.Second, ports.NopLogger{})
	_, err := service.Register(
		context.Background(),
		"player@example.com",
		"PlayerOne",
		"password123",
	)
	if !errors.Is(err, ports.ErrAuthUnavailable) {
		t.Fatalf("error = %v, want auth unavailable", err)
	}
}

func TestAuthLoginResolvesUsernameToEmail(t *testing.T) {
	repository := &fakeUsernameRepository{email: "player@example.com"}
	provider := &fakeAuthProvider{signinSession: domain.AuthSession{AccessToken: "token"}}
	service := NewAuth(repository, provider, time.Second, ports.NopLogger{})
	session, err := service.Login(context.Background(), "PLAYERONE", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if session.AccessToken != "token" || repository.lookupUsername != "PLAYERONE" ||
		provider.signinEmail != "player@example.com" || provider.signinPassword != "password123" {
		t.Fatalf("session = %#v, repository = %#v, provider = %#v", session, repository, provider)
	}
}

func TestAuthLoginHidesMissingUsername(t *testing.T) {
	repository := &fakeUsernameRepository{lookupErr: ports.ErrUsernameNotFound}
	service := NewAuth(repository, &fakeAuthProvider{}, time.Second, ports.NopLogger{})
	_, err := service.Login(context.Background(), "MissingUser", "password123")
	if !errors.Is(err, ports.ErrInvalidCredentials) {
		t.Fatalf("error = %v, want invalid credentials", err)
	}
}

func TestAuthRefreshPassesOpaqueTokenToProvider(t *testing.T) {
	provider := &fakeAuthProvider{refreshSession: domain.AuthSession{
		AccessToken:  "new-access-token",
		RefreshToken: "new-refresh-token",
	}}
	service := NewAuth(&fakeUsernameRepository{}, provider, time.Second, ports.NopLogger{})
	session, err := service.Refresh(context.Background(), "current-refresh-token")
	if err != nil {
		t.Fatal(err)
	}
	if session.AccessToken != "new-access-token" ||
		provider.refreshToken != "current-refresh-token" {
		t.Fatalf("session = %#v, refresh token = %q", session, provider.refreshToken)
	}
}

func TestAuthRefreshRejectsMalformedTokenBeforeProviderCall(t *testing.T) {
	provider := &fakeAuthProvider{}
	service := NewAuth(&fakeUsernameRepository{}, provider, time.Second, ports.NopLogger{})
	_, err := service.Refresh(context.Background(), " invalid token ")
	if !errors.Is(err, ports.ErrInvalidAuthInput) {
		t.Fatalf("error = %v, want invalid input", err)
	}
	if provider.refreshToken != "" {
		t.Fatalf("provider received refresh token %q", provider.refreshToken)
	}
}
