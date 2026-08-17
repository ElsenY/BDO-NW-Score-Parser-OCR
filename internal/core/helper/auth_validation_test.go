package helper

import (
	"strings"
	"testing"
)

func TestValidateUsername(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		input     string
		want      string
		wantValid bool
	}{
		{name: "valid", input: " Player_1 ", want: "Player_1", wantValid: true},
		{name: "too short", input: "ab", want: "ab", wantValid: false},
		{name: "invalid character", input: "player-one", want: "player-one", wantValid: false},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, valid := ValidateUsername(test.input)
			if got != test.want || valid != test.wantValid {
				t.Fatalf("ValidateUsername(%q) = (%q, %t), want (%q, %t)", test.input, got, valid, test.want, test.wantValid)
			}
		})
	}
}

func TestValidateEmail(t *testing.T) {
	t.Parallel()

	got, valid := ValidateEmail(" Player@Example.COM ")
	if !valid || got != "player@example.com" {
		t.Fatalf("ValidateEmail() = (%q, %t), want (%q, true)", got, valid, "player@example.com")
	}

	for _, value := range []string{"invalid", "Display Name <player@example.com>", strings.Repeat("a", 255)} {
		if _, valid := ValidateEmail(value); valid {
			t.Fatalf("ValidateEmail(%q) unexpectedly succeeded", value)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	t.Parallel()

	if !ValidatePassword("12345678") {
		t.Fatal("eight-byte password should be valid")
	}
	for _, value := range []string{"1234567", strings.Repeat("a", 129), string([]byte{0xff})} {
		if ValidatePassword(value) {
			t.Fatalf("ValidatePassword(%q) unexpectedly succeeded", value)
		}
	}
}

func TestValidateRefreshToken(t *testing.T) {
	t.Parallel()

	if !ValidateRefreshToken("v1.valid-refresh-token") {
		t.Fatal("opaque refresh token should be valid")
	}
	for _, value := range []string{
		"",
		" token-with-spaces ",
		"token\nwith-control",
		strings.Repeat("a", maximumRefreshTokenBytes+1),
		string([]byte{0xff}),
	} {
		if ValidateRefreshToken(value) {
			t.Fatalf("ValidateRefreshToken(%q) unexpectedly succeeded", value)
		}
	}
}
