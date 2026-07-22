package main

import (
	"os"
	"path/filepath"
	"strings"
)

// collectKnownBrowser implements Part 1: for each target filename under
// spec.BasePath, copy every match into <outputDir>/<spec.Name>/<profile>/,
// where profile is the parent directory name (so multiple profiles under
// one browser are all preserved, not just Default). If the target file sits
// directly in spec.BasePath with no profile subfolder (e.g. DuckDuckGo's
// single Database.sqlite), the profile is labeled "Default" rather than the
// literal parent folder name.
func collectKnownBrowser(spec BrowserSpec, outputDir string, log *LogBuilder) {
	info, err := os.Stat(spec.BasePath)
	if err != nil || !info.IsDir() {
		log.NotFound(spec.Name, spec.BasePath)
		return
	}

	found := 0
	for _, target := range spec.Files {
		_ = filepath.Walk(spec.BasePath, func(path string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() {
				return nil
			}
			if fi.Name() != target {
				return nil
			}
			found++
			profileDir := filepath.Dir(path)
			profile := "Default"
			if profileDir != filepath.Clean(spec.BasePath) {
				profile = filepath.Base(profileDir)
			}
			dst := filepath.Join(outputDir, spec.Name, profile, fi.Name())
			if _, cerr := copyFile(path, dst); cerr != nil {
				log.ErrorCollect(spec.Name, profile, path)
				return nil
			}
			log.Collected(spec.Name, profile, path, fi.Size())
			return nil
		})
	}

	if found == 0 {
		log.Empty(spec.Name, spec.BasePath)
	}
}

// maxScanDepth mirrors `find -maxdepth 5` (macOS) / `Get-ChildItem -Depth 5`
// (Windows) in the original scripts — deep enough to catch nested browser
// profile layouts (e.g. Zoho/Ulaa/Default Work/History, or a sandboxed app's
// Containers/<bundle-id>/Data/Library/Application Support/.../History) without
// scanning the entire home directory.
const maxScanDepth = 5

// ScanRoot is one Part 2 scan location. DestPrefix, when non-empty, is
// prepended to both the output destination path AND the log's browser label
// for everything found under Path. This exists because on macOS, each
// sandboxed app's own Application Support tree (under ~/Library/Containers)
// is scanned as a separate root — without a DestPrefix identifying which
// container a match came from, two different sandboxed apps/packages that
// happen to share a same-named first-level subfolder (e.g. both have
// "Default/History") would collide and silently overwrite one another at the
// same output path, or (Windows Packages) get merged into one generic bucket.
// Kind labels which per-app isolation mechanism this root represents (e.g.
// "Sandboxed" for macOS Containers, "Packaged" for Windows Packages) — only
// meaningful when DestPrefix is set. SkipDirs lets a broad root (e.g. Windows'
// AppData\Local) exclude a subtree that's separately scanned as its own
// DestPrefixed roots instead (e.g. AppData\Local\Packages), so it isn't
// double-collected under the wrong (generic) name.
type ScanRoot struct {
	Path       string
	DestPrefix string
	Kind       string
	SkipDirs   []string
}

// scanUnknownBrowsers implements Part 2: recursively scans each root for
// files named History / places.sqlite / History.db that weren't already
// matched by a known BrowserSpec, verifies the SQLite magic header, and
// copies them preserving the full relative path from the scan root — so
// an analyst can tell e.g. "Zoho/Ulaa/Default Work/History" apart from a
// generic "Unknown" bucket.
func scanUnknownBrowsers(scanRoots []ScanRoot, knownBasePaths []string, outputDir string, log *LogBuilder) {
	targetNames := map[string]bool{
		"History":       true,
		"places.sqlite": true,
		"History.db":    true,
	}

	for _, root := range scanRoots {
		rootInfo, err := os.Stat(root.Path)
		if err != nil || !rootInfo.IsDir() {
			continue
		}

		_ = filepath.Walk(root.Path, func(path string, fi os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			if fi.IsDir() {
				for _, skip := range root.SkipDirs {
					if filepath.Clean(path) == filepath.Clean(skip) {
						return filepath.SkipDir
					}
				}
				rel, _ := filepath.Rel(root.Path, path)
				if rel != "." && strings.Count(rel, string(filepath.Separator)) >= maxScanDepth {
					return filepath.SkipDir
				}
				return nil
			}
			if !targetNames[fi.Name()] {
				return nil
			}

			for _, known := range knownBasePaths {
				if hasPathPrefix(path, known) {
					return nil // already collected by Part 1
				}
			}

			if !isSQLite(path) {
				return nil
			}

			rel, err := filepath.Rel(root.Path, path)
			if err != nil {
				return nil
			}

			destRel := rel
			browserName := strings.Split(filepath.ToSlash(rel), "/")[0]
			if root.DestPrefix != "" {
				destRel = filepath.Join(root.DestPrefix, rel)
				browserName = filepath.Base(root.DestPrefix)
			}

			dst := filepath.Join(outputDir, destRel)
			if _, cerr := copyFile(path, dst); cerr != nil {
				log.ErrorUnknown(path)
				return nil
			}
			if root.DestPrefix != "" {
				log.CollectedGrouped(browserName, root.Kind, path, fi.Size())
			} else {
				log.CollectedUnknown(browserName, path, fi.Size())
			}
			return nil
		})
	}
}
