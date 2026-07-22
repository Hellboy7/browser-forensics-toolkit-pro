package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const zipPassword = "infected"

func main() {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown-host"
	}
	unixTs := time.Now().Unix()
	folderName := fmt.Sprintf("%s_%d", hostname, unixTs)

	tempDir := platformTempDir()
	outputDir := filepath.Join(tempDir, folderName)
	zipPath := filepath.Join(tempDir, folderName+".zip")

	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: could not create output folder %s: %v\n", outputDir, err)
		os.Exit(1)
	}

	user, err := platformConsoleUser()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: could not determine logged-in console user: %v\n", err)
		os.Exit(1)
	}
	homeDir := platformHomeDir(user)

	log := &LogBuilder{}
	osLabel, osVersion := platformOSVersion()
	log.Header(hostname, user, osLabel, osVersion, unixTs, zipPath)

	// --- Part 1: known browsers ---
	log.Section("Part 1: Known Browsers")
	knownBrowsers := platformKnownBrowsers(homeDir)
	for _, spec := range knownBrowsers {
		collectKnownBrowser(spec, outputDir, log)
	}

	// Platform-specific extras (Safari Downloads.plist on macOS; no-op on Windows)
	platformCollectExtras(homeDir, outputDir, log)

	// --- Part 2: unknown / new browsers ---
	log.Section("Part 2: Unknown / New Browsers")
	knownBasePaths := make([]string, 0, len(knownBrowsers))
	for _, spec := range knownBrowsers {
		knownBasePaths = append(knownBasePaths, spec.BasePath)
	}
	scanUnknownBrowsers(platformScanRoots(homeDir), knownBasePaths, outputDir, log)

	// --- Summary + save log ---
	log.WriteSummary()
	if _, err := log.Save(outputDir, unixTs); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: could not write execution log: %v\n", err)
	}

	// --- Zip with password, delete plaintext folder ---
	if err := createPasswordZip(outputDir, zipPath, folderName, zipPassword); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: could not create zip: %v\n", err)
		os.Exit(1)
	}
	if err := os.RemoveAll(outputDir); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: could not remove plaintext folder %s: %v\n", outputDir, err)
	}

	fmt.Println()
	fmt.Println("=== Collection Complete ===")
	fmt.Printf("File : %s\n", zipPath)
	fmt.Println()
	fmt.Println("Once zip is copied, delete it with:")
	fmt.Printf("  rm -f %q\n", zipPath)
}
