package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Address                   string
	DatabaseURL               string
	SupabaseURL               string
	SupabaseAPIKey            string
	SupabaseSecretKey         string
	PythonBin                 string
	ScriptPath                string
	ClassIconsPath            string
	FailedOutputPath          string
	OCRLanguage               string
	OCRCellRecognitionModel   string
	OCRFamilyRecognitionModel string
	MaxUploadBytes            int64
	MaxBatchImages            int
	OCRTimeout                time.Duration
	OCRConcurrency            int
	ImportJobRetention        time.Duration
}

func Load() (Config, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return Config{}, fmt.Errorf("get working directory: %w", err)
	}

	address := strings.TrimSpace(os.Getenv("HTTP_ADDR"))
	if address == "" {
		if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
			address = ":" + port
		} else {
			address = ":3000"
		}
	}
	databaseURL, err := requiredEnv("DATABASE_URL")
	if err != nil {
		return Config{}, err
	}
	supabaseURL, err := requiredEnv("SUPABASE_URL")
	if err != nil {
		return Config{}, err
	}
	supabaseAPIKey := strings.TrimSpace(os.Getenv("SUPABASE_PUBLISHABLE_KEY"))
	if supabaseAPIKey == "" {
		supabaseAPIKey = strings.TrimSpace(os.Getenv("SUPABASE_ANON_KEY"))
	}
	if supabaseAPIKey == "" {
		return Config{}, errors.New(
			"SUPABASE_PUBLISHABLE_KEY or SUPABASE_ANON_KEY must be set",
		)
	}
	supabaseSecretKey, err := requiredEnv("SUPABASE_SECRET_KEY")
	if err != nil {
		return Config{}, err
	}

	scriptPath, err := absolutePath(
		workingDirectory,
		envOrDefault("OCR_SCRIPT", "node_war_scoreboard_ocr.py"),
	)
	if err != nil {
		return Config{}, fmt.Errorf("resolve OCR_SCRIPT: %w", err)
	}
	if err := requireFile(scriptPath, "OCR script"); err != nil {
		return Config{}, err
	}

	classIconsPath, err := absolutePath(
		workingDirectory,
		envOrDefault("CLASS_ICONS_DIR", filepath.Join("assets", "class_icons")),
	)
	if err != nil {
		return Config{}, fmt.Errorf("resolve CLASS_ICONS_DIR: %w", err)
	}
	if err := requireFile(filepath.Join(classIconsPath, "manifest.json"), "class-icon manifest"); err != nil {
		return Config{}, err
	}
	failedOutputPath, err := absolutePath(
		workingDirectory,
		envOrDefault("FAILED_OUTPUT_DIR", "failed"),
	)
	if err != nil {
		return Config{}, fmt.Errorf("resolve FAILED_OUTPUT_DIR: %w", err)
	}

	pythonBin, err := resolvePython(workingDirectory)
	if err != nil {
		return Config{}, err
	}

	maxUploadMB, err := positiveIntEnv("MAX_UPLOAD_MB", 25)
	if err != nil {
		return Config{}, err
	}
	maxBatchImages, err := positiveIntEnv("MAX_BATCH_IMAGES", 10)
	if err != nil {
		return Config{}, err
	}
	ocrConcurrency, err := positiveIntEnv("OCR_CONCURRENCY", 1)
	if err != nil {
		return Config{}, err
	}
	ocrLanguage := envOrDefault("OCR_LANG", "en")
	ocrCellRecognitionModel := envOrDefault(
		"OCR_CELL_RECOGNITION_MODEL",
		"PP-OCRv6_medium_rec",
	)
	ocrFamilyRecognitionModel := envOrDefault(
		"OCR_FAMILY_RECOGNITION_MODEL",
		"th_PP-OCRv5_mobile_rec",
	)

	ocrTimeout := 10 * time.Minute
	if value := strings.TrimSpace(os.Getenv("OCR_TIMEOUT")); value != "" {
		ocrTimeout, err = time.ParseDuration(value)
		if err != nil || ocrTimeout <= 0 {
			return Config{}, fmt.Errorf("OCR_TIMEOUT must be a positive Go duration such as 10m")
		}
	}
	importJobRetention := 24 * time.Hour
	if value := strings.TrimSpace(os.Getenv("IMPORT_JOB_RETENTION")); value != "" {
		importJobRetention, err = time.ParseDuration(value)
		if err != nil || importJobRetention <= 0 {
			return Config{}, fmt.Errorf(
				"IMPORT_JOB_RETENTION must be a positive Go duration such as 24h",
			)
		}
	}

	return Config{
		Address:                   address,
		DatabaseURL:               databaseURL,
		SupabaseURL:               supabaseURL,
		SupabaseAPIKey:            supabaseAPIKey,
		SupabaseSecretKey:         supabaseSecretKey,
		PythonBin:                 pythonBin,
		ScriptPath:                scriptPath,
		ClassIconsPath:            classIconsPath,
		FailedOutputPath:          failedOutputPath,
		OCRLanguage:               ocrLanguage,
		OCRCellRecognitionModel:   ocrCellRecognitionModel,
		OCRFamilyRecognitionModel: ocrFamilyRecognitionModel,
		MaxUploadBytes:            int64(maxUploadMB) * 1024 * 1024,
		MaxBatchImages:            maxBatchImages,
		OCRTimeout:                ocrTimeout,
		OCRConcurrency:            ocrConcurrency,
		ImportJobRetention:        importJobRetention,
	}, nil
}

func requiredEnv(name string) (string, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", fmt.Errorf("%s must be set", name)
	}
	return value, nil
}

func resolvePython(workingDirectory string) (string, error) {
	if configured := strings.TrimSpace(os.Getenv("PYTHON_BIN")); configured != "" {
		return resolveExecutable(workingDirectory, configured)
	}

	for _, candidate := range []string{
		filepath.Join(workingDirectory, ".venv", "bin", "python"),
		filepath.Join(workingDirectory, "..", ".venv", "bin", "python"),
	} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return filepath.Abs(candidate)
		}
	}

	return resolveExecutable(workingDirectory, "python3")
}

func resolveExecutable(workingDirectory, name string) (string, error) {
	if filepath.IsAbs(name) || strings.ContainsRune(name, filepath.Separator) {
		path, err := absolutePath(workingDirectory, name)
		if err != nil {
			return "", err
		}
		if err := requireFile(path, "Python executable"); err != nil {
			return "", err
		}
		return path, nil
	}

	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("find Python executable %q: %w", name, err)
	}
	return path, nil
}

func absolutePath(workingDirectory, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(workingDirectory, path)
	}
	return filepath.Abs(path)
}

func requireFile(path, description string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%s does not exist at %s: %w", description, path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory: %s", description, path)
	}
	return nil
}

func positiveIntEnv(name string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return parsed, nil
}

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
