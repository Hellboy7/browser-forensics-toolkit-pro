package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	yekazip "github.com/yeka/zip"
)

// BrowserSpec describes one known-browser location to look for.
// Files is the list of history/db filenames this browser might have
// under BasePath (searched recursively, one match per profile).
type BrowserSpec struct {
	Name     string
	BasePath string
	Files    []string
}

const sqliteMagic = "SQLite format 3\x00"

// isSQLite verifies the first 16 bytes of a file match the SQLite header,
// mirroring the `file` (macOS) / byte-read (Windows) magic check in the
// original shell/PowerShell collection scripts.
func isSQLite(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	buf := make([]byte, 16)
	n, err := io.ReadFull(f, buf)
	if err != nil || n < 16 {
		return false
	}
	return string(buf) == sqliteMagic
}

// humanSize renders a byte count the same rough way `du -sh` / "{0:N0} bytes"
// do in the original scripts — good enough for an execution log, not exact.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%dB", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// hasPathPrefix reports whether target is inside (or equal to) base,
// used to exclude Part-1 known-browser paths from the Part-2 broad scan.
func hasPathPrefix(target, base string) bool {
	target = filepath.Clean(target)
	base = filepath.Clean(base)
	return target == base || strings.HasPrefix(target, base+string(filepath.Separator))
}

// copyFile copies src to dst, creating parent directories as needed.
func copyFile(src, dst string) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	defer out.Close()

	return io.Copy(out, in)
}

// ---------------------------------------------------------------------------
// Execution log — same [COLLECTED]/[EMPTY]/[NOT FOUND]/[ERROR] line format
// as Script-execution-results-<timestamp>.txt in the bash/PowerShell scripts,
// since extract_browser_artifacts.py's Execution Log sheet colour-codes rows
// by matching on these exact prefixes.
// ---------------------------------------------------------------------------

type LogBuilder struct {
	lines []string
}

func (l *LogBuilder) Line(s string) {
	l.lines = append(l.lines, s)
}

func (l *LogBuilder) Section(title string) {
	l.Line("")
	l.Line("==========================================")
	l.Line("  " + title)
	l.Line("==========================================")
}

// Collected/ErrorCollect/Empty/NotFound — Part 1 known-browser lines, one per profile.
func (l *LogBuilder) Collected(browser, profile, path string, size int64) {
	l.Line(fmt.Sprintf("[COLLECTED]  %s | Profile: %s | %s | Size: %s", browser, profile, path, humanSize(size)))
}

func (l *LogBuilder) ErrorCollect(browser, profile, path string) {
	l.Line(fmt.Sprintf("[ERROR]      %s | Profile: %s | %s | Copy failed", browser, profile, path))
}

func (l *LogBuilder) Empty(browser, basePath string) {
	l.Line(fmt.Sprintf("[EMPTY]      %s | No history files found in %s", browser, basePath))
}

func (l *LogBuilder) NotFound(browser, basePath string) {
	l.Line(fmt.Sprintf("[NOT FOUND]  %s | Path: %s", browser, basePath))
}

// CollectedUnknown/ErrorUnknown — Part 2 broad-scan lines (no profile concept, full path shown instead).
func (l *LogBuilder) CollectedUnknown(browser, path string, size int64) {
	l.Line(fmt.Sprintf("[COLLECTED]  %s (Unknown) | %s | Size: %s", browser, path, humanSize(size)))
}

// CollectedGrouped is for matches found under a per-app isolation tree that
// needs a DestPrefix to avoid collisions — macOS App Sandbox Containers
// (kind "Sandboxed") and Windows Store/UWP Packages (kind "Packaged") both
// use this, so an analyst can tell at a glance which isolation mechanism a
// match came from rather than the regular Application Support/AppData tree.
func (l *LogBuilder) CollectedGrouped(browser, kind, path string, size int64) {
	l.Line(fmt.Sprintf("[COLLECTED]  %s (Unknown, %s) | %s | Size: %s", browser, kind, path, humanSize(size)))
}

func (l *LogBuilder) ErrorUnknown(path string) {
	l.Line(fmt.Sprintf("[ERROR]      %s | Copy failed", path))
}

// CollectedFile/ErrorFile/NotFoundFile — single named-file collection (Safari Downloads.plist),
// which has no "Profile:" field in the original scripts.
func (l *LogBuilder) CollectedFile(browser, label, path string, size int64) {
	l.Line(fmt.Sprintf("[COLLECTED]  %s | %s | %s | Size: %s", browser, label, path, humanSize(size)))
}

func (l *LogBuilder) ErrorFile(browser, label, path string) {
	l.Line(fmt.Sprintf("[ERROR]      %s | %s | %s | Copy failed", browser, label, path))
}

func (l *LogBuilder) NotFoundFile(browser, label, path string) {
	l.Line(fmt.Sprintf("[NOT FOUND]  %s | %s | %s", browser, label, path))
}

// Header writes the standard header block. osLabel/osVersion let each
// platform file supply its own line (e.g. "macOS Version" / "Windows Version").
func (l *LogBuilder) Header(hostname, user, osLabel, osVersion string, unixTs int64, zipPath string) {
	l.Line("==========================================")
	l.Line("  Browser Forensics Collection Log")
	l.Line("==========================================")
	l.Line(fmt.Sprintf("Collection Timestamp : %s", time.Now().UTC().Format("2006-01-02 15:04:05 UTC")))
	l.Line(fmt.Sprintf("Unix Timestamp       : %d", unixTs))
	l.Line(fmt.Sprintf("Hostname             : %s", hostname))
	l.Line(fmt.Sprintf("Logged-in User       : %s", user))
	l.Line(fmt.Sprintf("%-21s: %s", osLabel, osVersion))
	l.Line(fmt.Sprintf("Output Zip           : %s", zipPath))
}

func (l *LogBuilder) countPrefix(prefix string) int {
	n := 0
	for _, line := range l.lines {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func (l *LogBuilder) WriteSummary() {
	l.Section("Collection Summary")
	l.Line(fmt.Sprintf("Files Collected : %d", l.countPrefix("[COLLECTED]")))
	l.Line(fmt.Sprintf("Errors          : %d", l.countPrefix("[ERROR]")))
	l.Line(fmt.Sprintf("Not Found       : %d", l.countPrefix("[NOT FOUND]")))
	l.Line(fmt.Sprintf("Completed At    : %s", time.Now().UTC().Format("2006-01-02 15:04:05 UTC")))
}

// Save writes the log to <outputDir>/Script-execution-results-<unixTs>.txt,
// matching the filename pattern extract_browser_artifacts.py looks for.
func (l *LogBuilder) Save(outputDir string, unixTs int64) (string, error) {
	path := filepath.Join(outputDir, fmt.Sprintf("Script-execution-results-%d.txt", unixTs))
	content := strings.Join(l.lines, "\n") + "\n"
	return path, os.WriteFile(path, []byte(content), 0o644)
}

// ---------------------------------------------------------------------------
// Password-protected zip — pure Go, no external zip/7z binary required.
// Uses traditional ZipCrypto (yekazip.StandardEncryption) to match the
// existing `zip -P` (macOS) / `7z -p` default behaviour so the same
// `unzip -P infected` / `7z x -pinfected` instructions in the README keep working.
// ---------------------------------------------------------------------------

// createPasswordZip zips the contents of sourceDir into zipPath, encrypted
// with password. Every entry is prefixed with rootName/ so the zip's root
// folder is named after the collection folder (hostname_timestamp), matching
// the current scripts' `cd /tmp && zip -r` behaviour.
func createPasswordZip(sourceDir, zipPath, rootName, password string) error {
	out, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer out.Close()

	zw := yekazip.NewWriter(out)
	defer zw.Close()

	err = filepath.Walk(sourceDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		entryName := filepath.ToSlash(filepath.Join(rootName, rel))

		w, err := zw.Encrypt(entryName, password, yekazip.StandardEncryption)
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()

		_, err = io.Copy(w, in)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}
