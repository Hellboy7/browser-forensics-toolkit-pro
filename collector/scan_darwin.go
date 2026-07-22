//go:build darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// platformTempDir matches the /tmp destination documented in the README
// and used by mac_browser.sh.
func platformTempDir() string {
	return "/tmp"
}

// platformHomeDir builds the user's home directory the same way the bash
// script does ("/Users/$CURRENT_USER"), rather than trusting $HOME — which
// points at /var/root when this binary runs as root (e.g. via an EDR remote
// response shell), silently breaking Safari/browser discovery.
func platformHomeDir(user string) string {
	return filepath.Join("/Users", user)
}

// platformConsoleUser mirrors: stat -f "%Su" /dev/console
func platformConsoleUser() (string, error) {
	out, err := exec.Command("stat", "-f", "%Su", "/dev/console").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// platformOSVersion mirrors: sw_vers -productVersion
func platformOSVersion() (label, version string) {
	out, err := exec.Command("sw_vers", "-productVersion").Output()
	if err != nil {
		return "macOS Version", "Unknown"
	}
	return "macOS Version", strings.TrimSpace(string(out))
}

// platformKnownBrowsers mirrors the BROWSERS array in mac_browser.sh.
func platformKnownBrowsers(homeDir string) []BrowserSpec {
	appSupport := filepath.Join(homeDir, "Library", "Application Support")
	return []BrowserSpec{
		{Name: "Chrome", BasePath: filepath.Join(appSupport, "Google", "Chrome"), Files: []string{"History"}},
		{Name: "Chromium", BasePath: filepath.Join(appSupport, "Chromium"), Files: []string{"History"}},
		{Name: "Edge", BasePath: filepath.Join(appSupport, "Microsoft Edge"), Files: []string{"History"}},
		{Name: "Brave", BasePath: filepath.Join(appSupport, "BraveSoftware", "Brave-Browser"), Files: []string{"History"}},
		{Name: "Opera", BasePath: filepath.Join(appSupport, "com.operasoftware.Opera"), Files: []string{"History"}},
		{Name: "Vivaldi", BasePath: filepath.Join(appSupport, "Vivaldi"), Files: []string{"History"}},
		{Name: "Arc", BasePath: filepath.Join(appSupport, "Arc"), Files: []string{"History"}},
		{Name: "Firefox", BasePath: filepath.Join(appSupport, "Firefox", "Profiles"), Files: []string{"places.sqlite"}},
		{Name: "Safari", BasePath: filepath.Join(homeDir, "Library", "Safari"), Files: []string{"History.db"}},
		// DuckDuckGo is an App Sandbox browser: its data lives under
		// Containers/<bundle-id>/Data/Library/Application Support, not
		// Application Support directly, and its history file is named
		// Database.sqlite (a Core Data store), not History/places.sqlite/History.db.
		{
			Name: "DuckDuckGo",
			BasePath: filepath.Join(homeDir, "Library", "Containers", "com.duckduckgo.macos.browser",
				"Data", "Library", "Application Support"),
			Files: []string{"Database.sqlite"},
		},
	}
}

// platformScanRoots is where Part 2's broad unknown-browser scan looks: the
// regular Application Support tree, plus every sandboxed app's own
// Application Support tree under ~/Library/Containers (App Sandbox apps like
// DuckDuckGo store their real data there instead). Known paths — e.g.
// DuckDuckGo's own container, already collected via Part 1 above — are
// excluded automatically by scanUnknownBrowsers, so no special-casing is
// needed here. Deliberately still only searches for History/places.sqlite/
// History.db in this broad scan (not Database.sqlite): that filename is a
// common generic Core Data store name used by many unrelated sandboxed
// apps, so adding it to the broad scan would risk sweeping in non-browser data.
func platformScanRoots(homeDir string) []ScanRoot {
	roots := []ScanRoot{{Path: filepath.Join(homeDir, "Library", "Application Support")}}

	containersBase := filepath.Join(homeDir, "Library", "Containers")
	entries, err := os.ReadDir(containersBase)
	if err != nil {
		return roots
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		appSupport := filepath.Join(containersBase, e.Name(), "Data", "Library", "Application Support")
		if info, err := os.Stat(appSupport); err == nil && info.IsDir() {
			// DestPrefix nests every match under Containers/<bundle-id>/... in the
			// output, exactly mirroring mac_browser.sh's Part 2b, so an
			// analyst can trace a match back to its sandboxed app and so matches
			// from different containers with same-named subfolders never collide.
			roots = append(roots, ScanRoot{
				Path:       appSupport,
				DestPrefix: filepath.Join("Containers", e.Name()),
				Kind:       "Sandboxed",
			})
		}
	}
	return roots
}

// platformCollectExtras collects Safari's Downloads.plist, which lives
// alongside History.db but isn't a SQLite file so Part 1/2 never touch it.
func platformCollectExtras(homeDir, outputDir string, log *LogBuilder) {
	src := filepath.Join(homeDir, "Library", "Safari", "Downloads.plist")
	info, err := os.Stat(src)
	if err != nil {
		log.NotFoundFile("Safari", "Downloads.plist", src)
		return
	}
	dst := filepath.Join(outputDir, "Safari", "Downloads.plist")
	if _, err := copyFile(src, dst); err != nil {
		log.ErrorFile("Safari", "Downloads.plist", src)
		return
	}
	log.CollectedFile("Safari", "Downloads.plist", src, info.Size())
}
