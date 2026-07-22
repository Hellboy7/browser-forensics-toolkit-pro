//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// platformTempDir matches C:\Windows\Temp, as used by win_browser.ps1.
func platformTempDir() string {
	return `C:\Windows\Temp`
}

func platformHomeDir(user string) string {
	return filepath.Join(`C:\Users`, user)
}

// platformConsoleUser reproduces the three-fallback chain from
// win_browser.ps1's Get-ConsoleUser, since this binary may run
// as SYSTEM (e.g. via EDR remote response) where the process token's user
// isn't the interactively logged-in console user.
func platformConsoleUser() (string, error) {
	if u, err := consoleUserViaCIM(); err == nil && u != "" {
		return u, nil
	}
	if u, err := consoleUserViaQuser(); err == nil && u != "" {
		return u, nil
	}
	if u, err := consoleUserViaExplorerOwner(); err == nil && u != "" {
		return u, nil
	}
	return "", errors.New("could not determine logged-in console user")
}

func runPowerShell(script string) (string, error) {
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func stripDomain(user string) string {
	if idx := strings.LastIndex(user, `\`); idx != -1 {
		return user[idx+1:]
	}
	return user
}

// Method 1: WMI ComputerSystem, via (Get-CimInstance Win32_ComputerSystem).UserName
func consoleUserViaCIM() (string, error) {
	out, err := runPowerShell(`(Get-CimInstance Win32_ComputerSystem -ErrorAction Stop).UserName`)
	if err != nil || out == "" {
		return "", errors.New("cim lookup failed")
	}
	return stripDomain(out), nil
}

// Method 2: quser, parse the line marked "Active"
var quserActiveLine = regexp.MustCompile(`^\s*>?\s*(\S+)`)

func consoleUserViaQuser() (string, error) {
	out, err := exec.Command("quser").Output()
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "Active") {
			if m := quserActiveLine.FindStringSubmatch(line); len(m) == 2 {
				return strings.TrimPrefix(m[1], ">"), nil
			}
		}
	}
	return "", errors.New("no active quser session found")
}

// Method 3: owner of the explorer.exe process
func consoleUserViaExplorerOwner() (string, error) {
	script := `$p = Get-CimInstance Win32_Process -Filter "Name='explorer.exe'" | Select-Object -First 1; if ($p) { (Invoke-CimMethod -InputObject $p -MethodName GetOwner).User }`
	out, err := runPowerShell(script)
	if err != nil || out == "" {
		return "", errors.New("explorer.exe owner lookup failed")
	}
	return out, nil
}

// platformOSVersion mirrors [System.Environment]::OSVersion.Version.ToString()
func platformOSVersion() (label, version string) {
	out, err := runPowerShell(`[System.Environment]::OSVersion.Version.ToString()`)
	if err != nil || out == "" {
		return "Windows Version", "Unknown"
	}
	return "Windows Version", out
}

// platformKnownBrowsers mirrors $KnownBrowsers in win_browser.ps1.
func platformKnownBrowsers(homeDir string) []BrowserSpec {
	localAppData := filepath.Join(homeDir, "AppData", "Local")
	roamingAppData := filepath.Join(homeDir, "AppData", "Roaming")

	return []BrowserSpec{
		{Name: "Chrome", BasePath: filepath.Join(localAppData, "Google", "Chrome", "User Data"), Files: []string{"History"}},
		{Name: "Chromium", BasePath: filepath.Join(localAppData, "Chromium", "User Data"), Files: []string{"History"}},
		{Name: "Edge", BasePath: filepath.Join(localAppData, "Microsoft", "Edge", "User Data"), Files: []string{"History"}},
		{Name: "Brave", BasePath: filepath.Join(localAppData, "BraveSoftware", "Brave-Browser", "User Data"), Files: []string{"History"}},
		{Name: "Opera", BasePath: filepath.Join(localAppData, "Opera Software", "Opera Stable"), Files: []string{"History"}},
		{Name: "Opera", BasePath: filepath.Join(roamingAppData, "Opera Software", "Opera Stable"), Files: []string{"History"}},
		{Name: "Vivaldi", BasePath: filepath.Join(localAppData, "Vivaldi", "User Data"), Files: []string{"History"}},
		{Name: "Firefox", BasePath: filepath.Join(roamingAppData, "Mozilla", "Firefox", "Profiles"), Files: []string{"places.sqlite"}},
	}
}

// platformScanRoots is where Part 2's broad unknown-browser scan looks:
// Local and Roaming AppData, plus every Windows Store/UWP "packaged" app's
// own isolated folder under AppData\Local\Packages\<PackageFamilyName>\...
// (that app-container mechanism is Windows' equivalent of macOS App Sandbox
// Containers). Real example that motivated this: DuckDuckGo's Windows build
// is a Store app whose history lives at
// Packages\DuckDuckGo.DesktopBrowser_<id>\LocalState\DDGWebView\Default\History
// — a standard Chromium-schema History file, fully parseable, but without a
// DestPrefix every packaged app's match got labeled just "Packages (Unknown)"
// and merged into one bucket. Confirmed with real test data: DuckDuckGo,
// Microsoft.MicrosoftOfficeHub, MicrosoftWindows.Client.CBS, and
// MicrosoftWindows.Client.WebExperience (each embedding Edge WebView2, same
// pattern as Teams' EBWebView under macOS Containers) all collapsed into a
// single "Packages" identity before this fix. The Local AppData root excludes
// the Packages subtree via SkipDirs so it isn't also double-collected there
// under the wrong (generic) name.
func platformScanRoots(homeDir string) []ScanRoot {
	localAppData := filepath.Join(homeDir, "AppData", "Local")
	roamingAppData := filepath.Join(homeDir, "AppData", "Roaming")
	packagesDir := filepath.Join(localAppData, "Packages")

	roots := []ScanRoot{
		{Path: localAppData, SkipDirs: []string{packagesDir}},
		{Path: roamingAppData},
	}

	entries, err := os.ReadDir(packagesDir)
	if err != nil {
		return roots
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		roots = append(roots, ScanRoot{
			Path:       filepath.Join(packagesDir, e.Name()),
			DestPrefix: filepath.Join("Packages", e.Name()),
			Kind:       "Packaged",
		})
	}
	return roots
}

// platformCollectExtras: no Windows-only extra artifact today (Safari
// Downloads.plist is macOS-only); kept for interface symmetry with scan_darwin.go.
func platformCollectExtras(homeDir, outputDir string, log *LogBuilder) {}
