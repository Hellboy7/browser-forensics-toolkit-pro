package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeSQLite(t *testing.T, path string, extra string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := sqliteMagic + extra
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsSQLite(t *testing.T) {
	dir := t.TempDir()

	valid := filepath.Join(dir, "History")
	writeFakeSQLite(t, valid, "some page content here")
	if !isSQLite(valid) {
		t.Errorf("expected %s to be detected as SQLite", valid)
	}

	invalid := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(invalid, []byte("just some plain text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if isSQLite(invalid) {
		t.Errorf("expected %s to NOT be detected as SQLite", invalid)
	}

	tooShort := filepath.Join(dir, "tiny")
	if err := os.WriteFile(tooShort, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if isSQLite(tooShort) {
		t.Errorf("expected short file %s to NOT be detected as SQLite", tooShort)
	}
}

func TestCollectKnownBrowserMultipleProfiles(t *testing.T) {
	srcRoot := t.TempDir()
	outputDir := t.TempDir()

	writeFakeSQLite(t, filepath.Join(srcRoot, "Default", "History"), "default profile data")
	writeFakeSQLite(t, filepath.Join(srcRoot, "Profile 1", "History"), "second profile data")

	spec := BrowserSpec{Name: "Chrome", BasePath: srcRoot, Files: []string{"History"}}
	log := &LogBuilder{}
	collectKnownBrowser(spec, outputDir, log)

	for _, profile := range []string{"Default", "Profile 1"} {
		dst := filepath.Join(outputDir, "Chrome", profile, "History")
		if _, err := os.Stat(dst); err != nil {
			t.Errorf("expected collected file at %s: %v", dst, err)
		}
	}

	collected := log.countPrefix("[COLLECTED]")
	if collected != 2 {
		t.Errorf("expected 2 [COLLECTED] lines, got %d", collected)
	}
}

func TestCollectKnownBrowserNotFound(t *testing.T) {
	outputDir := t.TempDir()
	spec := BrowserSpec{Name: "Ghost", BasePath: filepath.Join(t.TempDir(), "does-not-exist"), Files: []string{"History"}}
	log := &LogBuilder{}
	collectKnownBrowser(spec, outputDir, log)

	if log.countPrefix("[NOT FOUND]") != 1 {
		t.Errorf("expected 1 [NOT FOUND] line, got lines: %v", log.lines)
	}
}

func TestCollectKnownBrowserEmpty(t *testing.T) {
	srcRoot := t.TempDir() // exists, but no History file inside
	outputDir := t.TempDir()
	spec := BrowserSpec{Name: "EmptyBrowser", BasePath: srcRoot, Files: []string{"History"}}
	log := &LogBuilder{}
	collectKnownBrowser(spec, outputDir, log)

	if log.countPrefix("[EMPTY]") != 1 {
		t.Errorf("expected 1 [EMPTY] line, got lines: %v", log.lines)
	}
}

func TestScanUnknownBrowsersFindsNewBrowserAndPreservesPath(t *testing.T) {
	scanRoot := t.TempDir()
	outputDir := t.TempDir()

	// Simulates a brand-new/unrecognized Chromium-based browser, e.g. Zoho/Ulaa,
	// nested under a vendor folder — Part 2 must preserve the full relative path.
	unknownHistory := filepath.Join(scanRoot, "Zoho", "Ulaa", "Default Work", "History")
	writeFakeSQLite(t, unknownHistory, "unknown browser history data")

	// A file that looks like a target name but isn't actually SQLite — must be skipped.
	fakeHistory := filepath.Join(scanRoot, "SomeApp", "History")
	if err := os.MkdirAll(filepath.Dir(fakeHistory), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeHistory, []byte("not actually sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A known-browser path that happens to sit under the same scan root — must be excluded.
	knownHistory := filepath.Join(scanRoot, "Google", "Chrome", "Default", "History")
	writeFakeSQLite(t, knownHistory, "already collected by part 1")
	knownBasePaths := []string{filepath.Join(scanRoot, "Google", "Chrome")}

	log := &LogBuilder{}
	scanUnknownBrowsers([]ScanRoot{{Path: scanRoot}}, knownBasePaths, outputDir, log)

	wantDst := filepath.Join(outputDir, "Zoho", "Ulaa", "Default Work", "History")
	if _, err := os.Stat(wantDst); err != nil {
		t.Errorf("expected unknown browser file preserved at %s: %v", wantDst, err)
	}

	if _, err := os.Stat(filepath.Join(outputDir, "SomeApp", "History")); err == nil {
		t.Errorf("non-SQLite file matching target name should NOT have been collected")
	}
	if _, err := os.Stat(filepath.Join(outputDir, "Google", "Chrome", "Default", "History")); err == nil {
		t.Errorf("known-browser path should have been excluded from Part 2, but was collected")
	}

	if log.countPrefix("[COLLECTED]") != 1 {
		t.Errorf("expected exactly 1 [COLLECTED] line from Part 2, got lines: %v", log.lines)
	}
}

// TestScanUnknownBrowsersDestPrefixPreventsCollision guards against a real
// bug found while testing: two different sandboxed-app scan roots (e.g. two
// different Containers/<bundle-id>/.../Application Support trees) can each
// contain a same-named first-level subfolder (here, both have "Default/History").
// Without a DestPrefix per root, both would land at the same output path and
// one would silently overwrite the other.
func TestScanUnknownBrowsersDestPrefixPreventsCollision(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	outputDir := t.TempDir()

	writeFakeSQLite(t, filepath.Join(rootA, "Default", "History"), "app A's history")
	writeFakeSQLite(t, filepath.Join(rootB, "Default", "History"), "app B's history")

	log := &LogBuilder{}
	scanUnknownBrowsers([]ScanRoot{
		{Path: rootA, DestPrefix: filepath.Join("Containers", "com.example.appA"), Kind: "Sandboxed"},
		{Path: rootB, DestPrefix: filepath.Join("Containers", "com.example.appB"), Kind: "Sandboxed"},
	}, nil, outputDir, log)

	dstA := filepath.Join(outputDir, "Containers", "com.example.appA", "Default", "History")
	dstB := filepath.Join(outputDir, "Containers", "com.example.appB", "Default", "History")

	gotA, errA := os.ReadFile(dstA)
	if errA != nil {
		t.Fatalf("expected app A's file at %s: %v", dstA, errA)
	}
	gotB, errB := os.ReadFile(dstB)
	if errB != nil {
		t.Fatalf("expected app B's file at %s: %v", dstB, errB)
	}

	if string(gotA) != sqliteMagic+"app A's history" {
		t.Errorf("app A's content wrong or overwritten: %q", gotA)
	}
	if string(gotB) != sqliteMagic+"app B's history" {
		t.Errorf("app B's content wrong or overwritten: %q", gotB)
	}

	if log.countPrefix("[COLLECTED]") != 2 {
		t.Errorf("expected 2 [COLLECTED] lines (one per container), got: %v", log.lines)
	}
	found := false
	for _, l := range log.lines {
		if strings.Contains(l, "(Unknown, Sandboxed)") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected at least one '(Unknown, Sandboxed)' log line, got: %v", log.lines)
	}
}

// TestScanUnknownBrowsersWindowsPackagesKindAndSeparation reproduces a real
// bug found via live Windows testing: DuckDuckGo (a Store/UWP app) and other
// packaged apps live under AppData\Local\Packages\<PackageFamilyName>\...,
// and without per-package DestPrefix roots they all collapsed into one
// generic "Packages (Unknown)" bucket in the log — losing the ability to
// tell DuckDuckGo's history apart from e.g. Microsoft.MicrosoftOfficeHub's.
func TestScanUnknownBrowsersWindowsPackagesKindAndSeparation(t *testing.T) {
	ddgRoot := t.TempDir()
	officeRoot := t.TempDir()
	outputDir := t.TempDir()

	writeFakeSQLite(t, filepath.Join(ddgRoot, "LocalState", "DDGWebView", "Default", "History"), "duckduckgo history")
	writeFakeSQLite(t, filepath.Join(officeRoot, "LocalState", "EBWebView", "Default", "History"), "office hub history")

	log := &LogBuilder{}
	scanUnknownBrowsers([]ScanRoot{
		{Path: ddgRoot, DestPrefix: filepath.Join("Packages", "DuckDuckGo.DesktopBrowser_ya2fgkz3nks94"), Kind: "Packaged"},
		{Path: officeRoot, DestPrefix: filepath.Join("Packages", "Microsoft.MicrosoftOfficeHub_8wekyb3d8bbwe"), Kind: "Packaged"},
	}, nil, outputDir, log)

	dstDDG := filepath.Join(outputDir, "Packages", "DuckDuckGo.DesktopBrowser_ya2fgkz3nks94", "LocalState", "DDGWebView", "Default", "History")
	dstOffice := filepath.Join(outputDir, "Packages", "Microsoft.MicrosoftOfficeHub_8wekyb3d8bbwe", "LocalState", "EBWebView", "Default", "History")

	if _, err := os.Stat(dstDDG); err != nil {
		t.Errorf("expected DuckDuckGo file preserved at %s: %v", dstDDG, err)
	}
	if _, err := os.Stat(dstOffice); err != nil {
		t.Errorf("expected Office Hub file preserved at %s: %v", dstOffice, err)
	}

	packagedCount := 0
	genericPackagesCount := 0
	for _, l := range log.lines {
		if strings.Contains(l, "(Unknown, Packaged)") {
			packagedCount++
		}
		if strings.Contains(l, "Packages (Unknown)") {
			genericPackagesCount++
		}
	}
	if packagedCount != 2 {
		t.Errorf("expected 2 '(Unknown, Packaged)' log lines, got %d: %v", packagedCount, log.lines)
	}
	if genericPackagesCount != 0 {
		t.Errorf("expected 0 generic 'Packages (Unknown)' lines (the exact bug this test guards against), got %d: %v", genericPackagesCount, log.lines)
	}
}

// TestScanUnknownBrowsersSkipDirs verifies a broad root can exclude a
// subtree (e.g. Windows' AppData\Local excluding \Packages, which is
// scanned separately as its own per-package DestPrefixed roots) without
// losing sibling content in the same root.
func TestScanUnknownBrowsersSkipDirs(t *testing.T) {
	root := t.TempDir()
	outputDir := t.TempDir()

	writeFakeSQLite(t, filepath.Join(root, "SomeBrowser", "Default", "History"), "regular app data")
	skipDir := filepath.Join(root, "Packages")
	writeFakeSQLite(t, filepath.Join(skipDir, "SomeApp", "History"), "should not be collected via the broad root")

	log := &LogBuilder{}
	scanUnknownBrowsers([]ScanRoot{
		{Path: root, SkipDirs: []string{skipDir}},
	}, nil, outputDir, log)

	if _, err := os.Stat(filepath.Join(outputDir, "SomeBrowser", "Default", "History")); err != nil {
		t.Errorf("expected sibling content outside SkipDirs to still be collected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outputDir, "Packages", "SomeApp", "History")); err == nil {
		t.Errorf("expected the SkipDirs subtree to be excluded from the broad root scan, but it was collected")
	}
	if log.countPrefix("[COLLECTED]") != 1 {
		t.Errorf("expected exactly 1 [COLLECTED] line (skip dir excluded), got: %v", log.lines)
	}
}

func TestHasPathPrefix(t *testing.T) {
	cases := []struct {
		target, base string
		want         bool
	}{
		{"/Users/a/Library/Application Support/Google/Chrome/Default/History", "/Users/a/Library/Application Support/Google/Chrome", true},
		{"/Users/a/Library/Application Support/Google/Chrome", "/Users/a/Library/Application Support/Google/Chrome", true},
		{"/Users/a/Library/Application Support/Microsoft Edge Beta/Default/History", "/Users/a/Library/Application Support/Microsoft Edge", false},
	}
	for _, c := range cases {
		if got := hasPathPrefix(c.target, c.base); got != c.want {
			t.Errorf("hasPathPrefix(%q, %q) = %v, want %v", c.target, c.base, got, c.want)
		}
	}
}
