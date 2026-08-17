package helper

import (
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	minimumPasswordBytes     = 8
	maximumPasswordBytes     = 128
	maximumEmailBytes        = 254
	maximumRefreshTokenBytes = 4096
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,30}$`)

// ValidateUsername trims surrounding whitespace and validates the username.
func ValidateUsername(value string) (string, bool) {
	value = strings.TrimSpace(value)
	return value, usernamePattern.MatchString(value)
}

// ValidateEmail normalizes an email for authentication and validates it.
func ValidateEmail(value string) (string, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || len(value) > maximumEmailBytes || !utf8.ValidString(value) {
		return "", false
	}
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Address != value || !strings.Contains(value, "@") {
		return "", false
	}
	return value, true
}

// ValidatePassword checks password size and UTF-8 validity without modifying it.
func ValidatePassword(value string) bool {
	return len(value) >= minimumPasswordBytes &&
		len(value) <= maximumPasswordBytes &&
		utf8.ValidString(value)
}

// ValidateRefreshToken checks an opaque refresh token without modifying it.
func ValidateRefreshToken(value string) bool {
	if value == "" || len(value) > maximumRefreshTokenBytes || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if unicode.IsSpace(character) || unicode.IsControl(character) {
			return false
		}
	}
	return true
}
