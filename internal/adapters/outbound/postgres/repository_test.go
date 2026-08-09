package postgres

import (
	"testing"
)

func TestPostgresUUIDRoundTrip(t *testing.T) {
	const expected = "9c26861c-5379-44a8-a34a-9f23d2f5fda8"
	value, err := postgresUUID(expected)
	if err != nil {
		t.Fatal(err)
	}
	if value.String() != expected {
		t.Fatalf("UUID = %q", value.String())
	}
}
