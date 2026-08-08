package main

import (
	"log"

	"bdo-node-war-score-parser/internal/adapters/inbound/httpapi"
	"bdo-node-war-score-parser/internal/adapters/outbound/pythonocr"
	"bdo-node-war-score-parser/internal/config"
	"bdo-node-war-score-parser/internal/core/services"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	ocrEngine := pythonocr.New(
		cfg.PythonBin,
		cfg.ScriptPath,
		cfg.ClassIconsPath,
		cfg.OCRConcurrency,
	)
	parseScoreboard := services.NewScoreboard(ocrEngine, cfg.OCRTimeout)
	app := httpapi.New(parseScoreboard, cfg.MaxUploadBytes)

	log.Printf("BDO Node War OCR API listening on %s", cfg.Address)
	log.Printf(
		"OCR command: %s %s (timeout %s, concurrency %d)",
		cfg.PythonBin,
		cfg.ScriptPath,
		cfg.OCRTimeout,
		cfg.OCRConcurrency,
	)
	log.Fatal(app.Listen(cfg.Address))
}
