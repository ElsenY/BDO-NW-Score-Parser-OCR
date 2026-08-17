package supabaseauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bdo-node-war-score-parser/internal/core/domain"
	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/google/uuid"
)

type Client struct {
	baseURL        string
	publishableKey string
	secretKey      string
	httpClient     *http.Client
}

var _ ports.AuthProvider = (*Client)(nil)

func NewClient(
	baseURL string,
	publishableKey string,
	secretKey string,
	httpClient *http.Client,
) (*Client, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("SUPABASE_URL must be an absolute URL")
	}
	if parsed.Scheme != "https" &&
		parsed.Hostname() != "localhost" &&
		parsed.Hostname() != "127.0.0.1" {
		return nil, errors.New("SUPABASE_URL must use HTTPS outside local development")
	}
	publishableKey = strings.TrimSpace(publishableKey)
	if publishableKey == "" {
		return nil, errors.New("supabase publishable key must not be empty")
	}
	secretKey = strings.TrimSpace(secretKey)
	if secretKey == "" {
		return nil, errors.New("supabase secret key must not be empty")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{
		baseURL:        strings.TrimRight(parsed.String(), "/") + "/auth/v1",
		publishableKey: publishableKey,
		secretKey:      secretKey,
		httpClient:     httpClient,
	}, nil
}

type authUser struct {
	ID         string             `json:"id"`
	Identities *[]json.RawMessage `json:"identities"`
}

type authResponse struct {
	AccessToken  string             `json:"access_token"`
	RefreshToken string             `json:"refresh_token"`
	TokenType    string             `json:"token_type"`
	ExpiresIn    int                `json:"expires_in"`
	User         *authUser          `json:"user"`
	ID           string             `json:"id"`
	Identities   *[]json.RawMessage `json:"identities"`
}

func (c *Client) SignUp(
	ctx context.Context,
	email string,
	password string,
) (string, *domain.AuthSession, bool, error) {
	response, err := c.doJSON(
		ctx,
		http.MethodPost,
		c.baseURL+"/signup",
		c.publishableKey,
		false,
		map[string]string{"email": email, "password": password},
	)
	if err != nil {
		return "", nil, false, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusBadRequest ||
		response.StatusCode == http.StatusUnprocessableEntity ||
		response.StatusCode == http.StatusConflict {
		discardAuthResponse(response.Body)
		return "", nil, false, ports.ErrRegistrationRejected
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		discardAuthResponse(response.Body)
		return "", nil, false, fmt.Errorf(
			"%w: Supabase signup returned status %d",
			ports.ErrAuthUnavailable,
			response.StatusCode,
		)
	}

	var payload authResponse
	if err := decodeAuthResponse(response.Body, &payload); err != nil {
		return "", nil, false, fmt.Errorf("%w: %v", ports.ErrAuthUnavailable, err)
	}
	userID := payload.ID
	identities := payload.Identities
	if payload.User != nil {
		userID = payload.User.ID
		identities = payload.User.Identities
	}
	parsedUserID, err := uuid.Parse(userID)
	if err != nil {
		return "", nil, false, fmt.Errorf(
			"%w: Supabase signup returned an invalid user ID",
			ports.ErrAuthUnavailable,
		)
	}
	// With email confirmation enabled, Supabase can deliberately return an
	// obfuscated user for an already registered email. An explicitly empty
	// identities list means this request did not create a new identity.
	if identities != nil && len(*identities) == 0 {
		return "", nil, false, ports.ErrRegistrationRejected
	}
	if payload.AccessToken == "" {
		return parsedUserID.String(), nil, true, nil
	}
	session, err := sessionFromResponse(payload)
	if err != nil {
		return "", nil, false, err
	}
	return parsedUserID.String(), &session, false, nil
}

func (c *Client) SignIn(
	ctx context.Context,
	email string,
	password string,
) (domain.AuthSession, error) {
	response, err := c.doJSON(
		ctx,
		http.MethodPost,
		c.baseURL+"/token?grant_type=password",
		c.publishableKey,
		false,
		map[string]string{"email": email, "password": password},
	)
	if err != nil {
		return domain.AuthSession{}, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusBadRequest ||
		response.StatusCode == http.StatusUnauthorized ||
		response.StatusCode == http.StatusForbidden ||
		response.StatusCode == http.StatusUnprocessableEntity {
		discardAuthResponse(response.Body)
		return domain.AuthSession{}, ports.ErrInvalidCredentials
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		discardAuthResponse(response.Body)
		return domain.AuthSession{}, fmt.Errorf(
			"%w: Supabase login returned status %d",
			ports.ErrAuthUnavailable,
			response.StatusCode,
		)
	}
	var payload authResponse
	if err := decodeAuthResponse(response.Body, &payload); err != nil {
		return domain.AuthSession{}, fmt.Errorf("%w: %v", ports.ErrAuthUnavailable, err)
	}
	return sessionFromResponse(payload)
}

func (c *Client) RefreshSession(
	ctx context.Context,
	refreshToken string,
) (domain.AuthSession, error) {
	response, err := c.doJSON(
		ctx,
		http.MethodPost,
		c.baseURL+"/token?grant_type=refresh_token",
		c.publishableKey,
		false,
		map[string]string{"refresh_token": refreshToken},
	)
	if err != nil {
		return domain.AuthSession{}, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusBadRequest ||
		response.StatusCode == http.StatusUnauthorized ||
		response.StatusCode == http.StatusForbidden ||
		response.StatusCode == http.StatusUnprocessableEntity {
		discardAuthResponse(response.Body)
		return domain.AuthSession{}, ports.ErrInvalidRefreshToken
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		discardAuthResponse(response.Body)
		return domain.AuthSession{}, fmt.Errorf(
			"%w: Supabase token refresh returned status %d",
			ports.ErrAuthUnavailable,
			response.StatusCode,
		)
	}
	var payload authResponse
	if err := decodeAuthResponse(response.Body, &payload); err != nil {
		return domain.AuthSession{}, fmt.Errorf("%w: %v", ports.ErrAuthUnavailable, err)
	}
	return sessionFromResponse(payload)
}

func (c *Client) DeleteUser(ctx context.Context, userID string) error {
	parsedUserID, err := uuid.Parse(userID)
	if err != nil {
		return fmt.Errorf("invalid cleanup user ID: %w", err)
	}
	response, err := c.doJSON(
		ctx,
		http.MethodDelete,
		c.baseURL+"/admin/users/"+parsedUserID.String(),
		c.secretKey,
		strings.HasPrefix(c.secretKey, "eyJ"),
		nil,
	)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	discardAuthResponse(response.Body)
	if response.StatusCode == http.StatusNotFound {
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf(
			"%w: Supabase user deletion returned status %d",
			ports.ErrAuthUnavailable,
			response.StatusCode,
		)
	}
	return nil
}

func (c *Client) doJSON(
	ctx context.Context,
	method string,
	endpoint string,
	apiKey string,
	useBearer bool,
	payload any,
) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode Supabase Auth request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("create Supabase Auth request: %w", err)
	}
	request.Header.Set("apikey", apiKey)
	request.Header.Set("Content-Type", "application/json")
	if useBearer {
		request.Header.Set("Authorization", "Bearer "+apiKey)
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: contact Supabase Auth: %v", ports.ErrAuthUnavailable, err)
	}
	return response, nil
}

func decodeAuthResponse(reader io.Reader, destination any) error {
	content, err := io.ReadAll(io.LimitReader(reader, maxAuthResponseBytes+1))
	if err != nil {
		return errors.New("read Supabase Auth response")
	}
	if len(content) > maxAuthResponseBytes {
		return errors.New("supabase auth response exceeds 1 MiB")
	}
	if err := json.Unmarshal(content, destination); err != nil {
		return errors.New("decode Supabase Auth response")
	}
	return nil
}

func discardAuthResponse(reader io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(reader, maxAuthResponseBytes))
}

func sessionFromResponse(payload authResponse) (domain.AuthSession, error) {
	if payload.AccessToken == "" || payload.RefreshToken == "" || payload.ExpiresIn <= 0 {
		return domain.AuthSession{}, fmt.Errorf(
			"%w: Supabase Auth returned an incomplete session",
			ports.ErrAuthUnavailable,
		)
	}
	tokenType := strings.TrimSpace(payload.TokenType)
	if tokenType == "" {
		tokenType = "bearer"
	}
	return domain.AuthSession{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
		TokenType:    tokenType,
		ExpiresIn:    payload.ExpiresIn,
	}, nil
}
