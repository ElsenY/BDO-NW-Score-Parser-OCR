package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type config struct {
	address        string
	pythonBin      string
	scriptPath     string
	classIconsPath string
	maxUploadBytes int64
	ocrTimeout     time.Duration
	ocrConcurrency int
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}

	runner := newPythonOCRRunner(
		cfg.pythonBin,
		cfg.scriptPath,
		cfg.classIconsPath,
		cfg.ocrConcurrency,
	)
	app := newApp(runner, cfg.maxUploadBytes, cfg.ocrTimeout)

	log.Printf("BDO Node War OCR API listening on %s", cfg.address)
	log.Printf(
		"OCR command: %s %s (timeout %s, concurrency %d)",
		cfg.pythonBin,
		cfg.scriptPath,
		cfg.ocrTimeout,
		cfg.ocrConcurrency,
	)
	log.Fatal(app.Listen(cfg.address))
}

func loadConfig() (config, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return config{}, fmt.Errorf("get working directory: %w", err)
	}

	address := strings.TrimSpace(os.Getenv("HTTP_ADDR"))
	if address == "" {
		if port := strings.TrimSpace(os.Getenv("PORT")); port != "" {
			address = ":" + port
		} else {
			address = ":3000"
		}
	}

	scriptPath, err := absolutePath(
		workingDirectory,
		envOrDefault("OCR_SCRIPT", "node_war_scoreboard_ocr.py"),
	)
	if err != nil {
		return config{}, fmt.Errorf("resolve OCR_SCRIPT: %w", err)
	}
	if err := requireFile(scriptPath, "OCR script"); err != nil {
		return config{}, err
	}

	classIconsPath, err := absolutePath(
		workingDirectory,
		envOrDefault("CLASS_ICONS_DIR", filepath.Join("assets", "class_icons")),
	)
	if err != nil {
		return config{}, fmt.Errorf("resolve CLASS_ICONS_DIR: %w", err)
	}
	if err := requireFile(filepath.Join(classIconsPath, "manifest.json"), "class-icon manifest"); err != nil {
		return config{}, err
	}

	pythonBin, err := resolvePython(workingDirectory)
	if err != nil {
		return config{}, err
	}

	maxUploadMB, err := positiveIntEnv("MAX_UPLOAD_MB", 25)
	if err != nil {
		return config{}, err
	}
	ocrConcurrency, err := positiveIntEnv("OCR_CONCURRENCY", 1)
	if err != nil {
		return config{}, err
	}

	ocrTimeout := 10 * time.Minute
	if value := strings.TrimSpace(os.Getenv("OCR_TIMEOUT")); value != "" {
		ocrTimeout, err = time.ParseDuration(value)
		if err != nil || ocrTimeout <= 0 {
			return config{}, fmt.Errorf("OCR_TIMEOUT must be a positive Go duration such as 10m")
		}
	}

	return config{
		address:        address,
		pythonBin:      pythonBin,
		scriptPath:     scriptPath,
		classIconsPath: classIconsPath,
		maxUploadBytes: int64(maxUploadMB) * 1024 * 1024,
		ocrTimeout:     ocrTimeout,
		ocrConcurrency: ocrConcurrency,
	}, nil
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
