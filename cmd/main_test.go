package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnvironmentLoadsDotEnvWithoutOverwritingProcessEnvironment(t *testing.T) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	temporaryDirectory := t.TempDir()
	t.Cleanup(func() {
		if err := os.Chdir(workingDirectory); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})
	if err := os.WriteFile(
		filepath.Join(temporaryDirectory, ".env"),
		[]byte("DOTENV_ONLY=from-file\nEXISTING_VALUE=from-file\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(temporaryDirectory); err != nil {
		t.Fatal(err)
	}

	unsetForTest(t, "DOTENV_ONLY")
	t.Setenv("EXISTING_VALUE", "from-process")
	if err := loadEnvironment(); err != nil {
		t.Fatal(err)
	}

	if value := os.Getenv("DOTENV_ONLY"); value != "from-file" {
		t.Fatalf("DOTENV_ONLY = %q, want %q", value, "from-file")
	}
	if value := os.Getenv("EXISTING_VALUE"); value != "from-process" {
		t.Fatalf("EXISTING_VALUE = %q, want %q", value, "from-process")
	}
}

func TestLoadEnvironmentAllowsMissingDotEnv(t *testing.T) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	temporaryDirectory := t.TempDir()
	t.Cleanup(func() {
		if err := os.Chdir(workingDirectory); err != nil {
			t.Errorf("restore working directory: %v", err)
		}
	})
	if err := os.Chdir(temporaryDirectory); err != nil {
		t.Fatal(err)
	}

	if err := loadEnvironment(); err != nil {
		t.Fatalf("missing .env returned an error: %v", err)
	}
}

func unsetForTest(t *testing.T, name string) {
	t.Helper()
	value, existed := os.LookupEnv(name)
	if err := os.Unsetenv(name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if existed {
			if err := os.Setenv(name, value); err != nil {
				t.Errorf("restore %s: %v", name, err)
			}
			return
		}
		if err := os.Unsetenv(name); err != nil {
			t.Errorf("unset %s: %v", name, err)
		}
	})
}
