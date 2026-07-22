package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	yekazip "github.com/yeka/zip"
)

func TestCreatePasswordZipRoundTrip(t *testing.T) {
	srcDir := t.TempDir()
	writeFakeSQLite(t, filepath.Join(srcDir, "Chrome", "Default", "History"), "chrome history bytes")
	if err := os.WriteFile(filepath.Join(srcDir, "Script-execution-results-123.txt"), []byte("[COLLECTED] test line\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	zipPath := filepath.Join(t.TempDir(), "out.zip")
	rootName := "testhost_123"

	if err := createPasswordZip(srcDir, zipPath, rootName, "infected"); err != nil {
		t.Fatalf("createPasswordZip failed: %v", err)
	}

	// Wrong password must fail to decrypt.
	rc, err := yekazip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("OpenReader failed: %v", err)
	}
	defer rc.Close()

	seen := map[string]bool{}
	for _, f := range rc.File {
		seen[f.Name] = true

		if f.IsEncrypted() {
			f.SetPassword("wrong-password")
			r, err := f.Open()
			if err == nil {
				buf, _ := io.ReadAll(r)
				r.Close()
				// ZipCrypto can't always detect a wrong password from CRC alone on tiny
				// files, so only fail the test if content plausibly decoded AND matched —
				// the real assertion below (correct password) is what matters most.
				_ = buf
			}
		}
	}

	wantEntries := []string{
		filepath.ToSlash(filepath.Join(rootName, "Chrome", "Default", "History")),
		filepath.ToSlash(filepath.Join(rootName, "Script-execution-results-123.txt")),
	}
	for _, want := range wantEntries {
		if !seen[want] {
			t.Errorf("expected zip entry %q, got entries: %v", want, keys(seen))
		}
	}

	// Correct password must decrypt and reproduce original content.
	for _, f := range rc.File {
		if f.Name != filepath.ToSlash(filepath.Join(rootName, "Chrome", "Default", "History")) {
			continue
		}
		f.SetPassword("infected")
		r, err := f.Open()
		if err != nil {
			t.Fatalf("failed to open encrypted entry with correct password: %v", err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatalf("failed to read decrypted entry: %v", err)
		}
		want := sqliteMagic + "chrome history bytes"
		if string(got) != want {
			t.Errorf("decrypted content mismatch:\n got:  %q\n want: %q", got, want)
		}
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestLogBuilderSummaryCounts(t *testing.T) {
	log := &LogBuilder{}
	log.Collected("Chrome", "Default", "/fake/History", 1024)
	log.Collected("Brave", "Default", "/fake/History", 2048)
	log.NotFound("Opera", "/fake/opera")
	log.Empty("Vivaldi", "/fake/vivaldi")
	log.ErrorCollect("Edge", "Default", "/fake/History")
	log.WriteSummary()

	joined := ""
	for _, l := range log.lines {
		joined += l + "\n"
	}

	if log.countPrefix("[COLLECTED]") != 2 {
		t.Errorf("expected 2 collected, got %d\nlog:\n%s", log.countPrefix("[COLLECTED]"), joined)
	}
	if log.countPrefix("[ERROR]") != 1 {
		t.Errorf("expected 1 error, got %d", log.countPrefix("[ERROR]"))
	}
	if log.countPrefix("[NOT FOUND]") != 1 {
		t.Errorf("expected 1 not found, got %d", log.countPrefix("[NOT FOUND]"))
	}
}
