//go:build darwin

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlatformScanRootsIncludesSandboxedContainers(t *testing.T) {
	home := t.TempDir()

	// A sandboxed app's Application Support tree, e.g. a hypothetical
	// sandboxed browser other than DuckDuckGo.
	sandboxedAppSupport := filepath.Join(home, "Library", "Containers", "com.example.sandboxedbrowser", "Data", "Library", "Application Support")
	if err := os.MkdirAll(sandboxedAppSupport, 0o755); err != nil {
		t.Fatal(err)
	}

	// A container with no Data/Library/Application Support at all — must be skipped, not error.
	incompleteContainer := filepath.Join(home, "Library", "Containers", "com.example.incomplete")
	if err := os.MkdirAll(incompleteContainer, 0o755); err != nil {
		t.Fatal(err)
	}

	regularAppSupport := filepath.Join(home, "Library", "Application Support")
	if err := os.MkdirAll(regularAppSupport, 0o755); err != nil {
		t.Fatal(err)
	}

	roots := platformScanRoots(home)

	byPath := map[string]ScanRoot{}
	for _, r := range roots {
		byPath[r.Path] = r
	}

	regular, ok := byPath[regularAppSupport]
	if !ok {
		t.Fatalf("expected regular scan root %s to be included, got roots: %v", regularAppSupport, roots)
	}
	if regular.DestPrefix != "" {
		t.Errorf("regular Application Support root should have no DestPrefix, got %q", regular.DestPrefix)
	}

	sandboxed, ok := byPath[sandboxedAppSupport]
	if !ok {
		t.Fatalf("expected sandboxed scan root %s to be included, got roots: %v", sandboxedAppSupport, roots)
	}
	wantPrefix := filepath.Join("Containers", "com.example.sandboxedbrowser")
	if sandboxed.DestPrefix != wantPrefix {
		t.Errorf("sandboxed root DestPrefix = %q, want %q", sandboxed.DestPrefix, wantPrefix)
	}

	if len(roots) != 2 {
		t.Errorf("expected exactly 2 scan roots (regular + 1 sandboxed), got %d: %v", len(roots), roots)
	}
}

func TestPlatformScanRootsNoContainersDir(t *testing.T) {
	home := t.TempDir() // no Library/Containers at all
	roots := platformScanRoots(home)
	if len(roots) != 1 {
		t.Errorf("expected exactly 1 scan root when Containers dir is absent, got %d: %v", len(roots), roots)
	}
}
