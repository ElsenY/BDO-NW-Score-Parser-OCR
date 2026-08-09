package supabaseauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"bdo-node-war-score-parser/internal/core/ports"
	"github.com/google/uuid"
)

const maxAuthResponseBytes = 1024 * 1024

type Verifier struct {
	userEndpoint string
	apiKey       string
	client       *http.Client
}

var _ ports.IdentityVerifier = (*Verifier)(nil)

func New(baseURL string, apiKey string, client *http.Client) (*Verifier, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("SUPABASE_URL must be an absolute URL")
	}
	if parsed.Scheme != "https" && parsed.Hostname() != "localhost" && parsed.Hostname() != "127.0.0.1" {
		return nil, errors.New("SUPABASE_URL must use HTTPS outside local development")
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, errors.New("Supabase publishable key must not be empty")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &Verifier{
		userEndpoint: strings.TrimRight(parsed.String(), "/") + "/auth/v1/user",
		apiKey:       apiKey,
		client:       client,
	}, nil
}

func (v *Verifier) VerifyAccessToken(
	ctx context.Context,
	accessToken string,
) (string, error) {
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return "", ports.ErrUnauthenticated
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, v.userEndpoint, nil)
	if err != nil {
		return "", fmt.Errorf("create Supabase Auth request: %w", err)
	}
	request.Header.Set("apikey", v.apiKey)
	request.Header.Set("Authorization", "Bearer "+accessToken)

	response, err := v.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("verify Supabase access token: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return "", ports.ErrUnauthenticated
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxAuthResponseBytes))
		return "", fmt.Errorf("Supabase Auth returned status %d", response.StatusCode)
	}

	var user struct {
		ID string `json:"id"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxAuthResponseBytes))
	if err := decoder.Decode(&user); err != nil {
		return "", fmt.Errorf("decode Supabase user: %w", err)
	}
	userID, err := uuid.Parse(user.ID)
	if err != nil {
		return "", fmt.Errorf("Supabase Auth returned invalid user ID: %w", err)
	}
	return userID.String(), nil
}
