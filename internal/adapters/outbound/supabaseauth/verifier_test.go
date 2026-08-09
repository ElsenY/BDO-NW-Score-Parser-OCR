package supabaseauth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"bdo-node-war-score-parser/internal/core/ports"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestVerifierReturnsAuthenticatedUser(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/auth/v1/user" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if r.Header.Get("apikey") != "publishable-key" {
			t.Fatalf("apikey = %q", r.Header.Get("apikey"))
		}
		if r.Header.Get("Authorization") != "Bearer user-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: io.NopCloser(strings.NewReader(
				`{"id":"9c26861c-5379-44a8-a34a-9f23d2f5fda8"}`,
			)),
		}, nil
	})}

	verifier, err := New("https://project.supabase.co", "publishable-key", client)
	if err != nil {
		t.Fatal(err)
	}
	userID, err := verifier.VerifyAccessToken(context.Background(), "user-token")
	if err != nil {
		t.Fatal(err)
	}
	if userID != "9c26861c-5379-44a8-a34a-9f23d2f5fda8" {
		t.Fatalf("user ID = %q", userID)
	}
}

func TestVerifierMapsRejectedTokenToUnauthenticated(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})}

	verifier, err := New("https://project.supabase.co", "publishable-key", client)
	if err != nil {
		t.Fatal(err)
	}
	_, err = verifier.VerifyAccessToken(context.Background(), "expired-token")
	if !errors.Is(err, ports.ErrUnauthenticated) {
		t.Fatalf("error = %v, want unauthenticated", err)
	}
}
