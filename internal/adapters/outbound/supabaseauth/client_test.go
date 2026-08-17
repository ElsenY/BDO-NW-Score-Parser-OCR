package supabaseauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"bdo-node-war-score-parser/internal/core/ports"
)

const testAuthUserID = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"

func TestClientSignsUpAndReturnsConfirmationRequired(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/v1/signup" || r.Header.Get("apikey") != "publishable-key" {
			t.Fatalf("path = %q, apikey = %q", r.URL.Path, r.Header.Get("apikey"))
		}
		var request map[string]string
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request["email"] != "player@example.com" || request["password"] != "password123" {
			t.Fatalf("request = %#v", request)
		}
		_, _ = w.Write([]byte(`{"user":{"id":"` + testAuthUserID + `","identities":[{}]}}`))
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "publishable-key", "sb_secret_test", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	userID, session, confirmationRequired, err := client.SignUp(
		context.Background(),
		"player@example.com",
		"password123",
	)
	if err != nil {
		t.Fatal(err)
	}
	if userID != testAuthUserID || session != nil || !confirmationRequired {
		t.Fatalf("user = %q, session = %#v, confirmation = %v", userID, session, confirmationRequired)
	}
}

func TestClientRejectsObfuscatedExistingSignup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"user":{"id":"` + testAuthUserID + `","identities":[]}}`))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "publishable-key", "sb_secret_test", server.Client())
	_, _, _, err := client.SignUp(context.Background(), "player@example.com", "password123")
	if !errors.Is(err, ports.ErrRegistrationRejected) {
		t.Fatalf("error = %v, want registration rejected", err)
	}
}

func TestClientSignsInAndReturnsSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/v1/token" || r.URL.Query().Get("grant_type") != "password" {
			t.Fatalf("URL = %s", r.URL.String())
		}
		_, _ = w.Write([]byte(`{
			"access_token":"access-token",
			"refresh_token":"refresh-token",
			"token_type":"bearer",
			"expires_in":3600
		}`))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "publishable-key", "sb_secret_test", server.Client())
	session, err := client.SignIn(context.Background(), "player@example.com", "password123")
	if err != nil {
		t.Fatal(err)
	}
	if session.AccessToken != "access-token" || session.RefreshToken != "refresh-token" {
		t.Fatalf("session = %#v", session)
	}
}

func TestClientRefreshesAndReturnsRotatedSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/auth/v1/token" ||
			r.URL.Query().Get("grant_type") != "refresh_token" {
			t.Fatalf("method = %q, URL = %s", r.Method, r.URL.String())
		}
		if r.Header.Get("apikey") != "publishable-key" ||
			r.Header.Get("Authorization") != "" {
			t.Fatalf(
				"apikey = %q, authorization = %q",
				r.Header.Get("apikey"),
				r.Header.Get("Authorization"),
			)
		}
		var request map[string]string
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request["refresh_token"] != "current-refresh-token" {
			t.Fatalf("request = %#v", request)
		}
		_, _ = w.Write([]byte(`{
			"access_token":"new-access-token",
			"refresh_token":"new-refresh-token",
			"token_type":"bearer",
			"expires_in":3600
		}`))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "publishable-key", "sb_secret_test", server.Client())
	session, err := client.RefreshSession(context.Background(), "current-refresh-token")
	if err != nil {
		t.Fatal(err)
	}
	if session.AccessToken != "new-access-token" ||
		session.RefreshToken != "new-refresh-token" {
		t.Fatalf("session = %#v", session)
	}
}

func TestClientMapsRejectedRefreshToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid refresh token"}`))
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "publishable-key", "sb_secret_test", server.Client())
	_, err := client.RefreshSession(context.Background(), "expired-refresh-token")
	if !errors.Is(err, ports.ErrInvalidRefreshToken) {
		t.Fatalf("error = %v, want invalid refresh token", err)
	}
}

func TestClientDeletesUserWithOpaqueSecretKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/auth/v1/admin/users/"+testAuthUserID {
			t.Fatalf("method = %q, path = %q", r.Method, r.URL.Path)
		}
		if r.Header.Get("apikey") != "sb_secret_test" || r.Header.Get("Authorization") != "" {
			t.Fatalf("apikey = %q, authorization = %q", r.Header.Get("apikey"), r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, _ := NewClient(server.URL, "publishable-key", "sb_secret_test", server.Client())
	if err := client.DeleteUser(context.Background(), testAuthUserID); err != nil {
		t.Fatal(err)
	}
}
