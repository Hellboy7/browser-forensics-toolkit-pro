# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

A forensic toolkit for collecting and extracting browser history and download artifacts from macOS and Windows endpoints, for authorized incident response / forensic investigations. Collection exists in two parallel implementations — the original `mac_browser.sh` / `win_browser.ps1` scripts, and a Go port (`collector/`) that compiles to a single native binary per platform. Both produce byte-for-byte-equivalent output (verified by direct comparison — see "Manual validation"). The Go collector has an automated test suite (`go test ./collector/...`); the shell/PowerShell scripts and the Python extractor do not — validate those manually by running the tools and inspecting output.

## Commands

```bash
# macOS collection (run on target device) — shell script
chmod +x mac_browser.sh
./mac_browser.sh
# Output: /tmp/<hostname>_<unix-timestamp>.zip (password: infected)

# Windows collection (run on target device) — PowerShell script
powershell.exe -ExecutionPolicy Bypass -File win_browser.ps1
# Output: C:\Windows\Temp\<hostname>_<unix-timestamp>.zip (password: infected, requires 7-Zip)

# Go collector — build once, run anywhere on that platform, no interpreter/7-Zip needed
make build-mac       # → dist/mac_browser
make build-windows   # → dist/win_browser.exe   (cross-compiled from any OS via GOOS=windows)
make build-all
make clean            # rm -rf dist/
./dist/mac_browser  # run directly, no arguments

# Extraction (run on analyst workstation, after unzipping either collector's output)
pip install openpyxl
python3 extract_browser_artifacts.py <input_folder> [output_folder]
# Output: <input_folder>/excel/{Browser}.xlsx + all_browsers.xlsx
```

There's no automated test suite. Validate changes by actually running collection on a real machine (or a folder that mimics the expected layout) and running the extractor against the output — see "Manual validation" below.

## Architecture

### Two-part browser detection (all three collectors)

`mac_browser.sh`, `win_browser.ps1`, and `collector/` (Go) all implement the same two-pass strategy and must be kept in sync when this logic changes:

- **Part 1 — known browsers**: hardcoded paths for Chrome, Edge, Brave, Chromium, Opera, Vivaldi, Arc (macOS only), Firefox, Safari (macOS only), DuckDuckGo (macOS only). Fast, and yields clean, predictable browser names.
- **Part 2 — unknown/new browsers**: a recursive scan of `Application Support` (macOS) / `Local`+`Roaming` AppData (Windows) for files named `History`, `places.sqlite`, or `History.db` that weren't already matched in Part 1. Each candidate is verified against the SQLite magic header (`SQLite format 3\0`) before being copied, to avoid false positives. The **full relative directory path** from the scan root is preserved as the destination path (e.g. `Zoho/Ulaa/Default Work/History`) — this is what lets an analyst identify an unrecognized browser after the fact instead of just seeing a generic "Unknown" folder.
- **Part 2b — per-app isolation scanning**: both platforms have a mechanism where certain apps run in their own isolated data folder, invisible to Part 2's regular scan roots:
  - macOS: App Sandbox apps (e.g. DuckDuckGo) store their real data under `~/Library/Containers/<bundle-id>/Data/Library/Application Support/`, not under `Application Support` directly.
  - Windows: Store/UWP-packaged apps store their real data under `AppData\Local\Packages\<PackageFamilyName>\...`, not directly under the regular `AppData\Local`/`Roaming` trees.
  Each isolated app's own tree is scanned the same way as Part 2 (same 3 target filenames, same SQLite header check), and matches are nested under `Containers/<bundle-id>/...` (macOS) or `Packages/<PackageFamilyName>/...` (Windows) in the output — see "Per-app isolation scanning" below for why that prefix is load-bearing, not cosmetic.
- Exclusion of already-known paths in Part 2 uses trailing-slash / prefix matching (e.g. `"Microsoft Edge/"`) specifically so it doesn't also swallow variants like `"Microsoft Edge Beta"`.
- DuckDuckGo is a special case worth remembering if a similar bug report comes in again, and its macOS and Windows builds are *completely different* under the hood:
  - macOS: history lives in a file named `Database.sqlite` (a Core Data store), not `History`/`places.sqlite`/`History.db`, which is why it needed a Part 1 entry with a custom filename rather than being caught by Part 2. `Database.sqlite` is deliberately *not* added to Part 2/2b's target filename list — it's a common generic Core Data store name used by many unrelated sandboxed apps, so scanning for it broadly would risk sweeping in non-browser data.
  - Windows: history is a **standard Chromium-schema `History` SQLite file** at `Packages\DuckDuckGo.DesktopBrowser_<id>\LocalState\DDGWebView\Default\History` (DuckDuckGo's Windows build embeds Edge WebView2), so it's caught automatically by Part 2b with no special-casing needed — it parses fine in the extractor, unlike the macOS Core Data store.

### Execution context: elevated/remote execution

All three collectors assume they may run as root (macOS, e.g. via EDR remote response tooling) or SYSTEM (Windows), not as the interactively logged-in user — `$HOME` / default profile resolution is unreliable in that context. Each resolves the actual console user explicitly before building any paths:

- macOS: `stat -f "%Su" /dev/console` (shell: inline; Go: `collector/scan_darwin.go` → `platformConsoleUser`)
- Windows: three-fallback chain — `Win32_ComputerSystem.UserName` → `quser` → owner of the `explorer.exe` process (PowerShell: `Get-ConsoleUser`; Go: `collector/scan_windows.go` → `platformConsoleUser`, which shells out to `powershell`/`quser` to reuse identical semantics rather than reimplementing WMI queries)

Safari collection additionally requires Full Disk Access (a macOS privacy control) on whatever process runs the collector.

### Collection output contract

All three collectors produce the same output shape, which `extract_browser_artifacts.py` depends on:

```
<hostname>_<timestamp>/
├── Script-execution-results-<timestamp>.txt   ← execution log, parsed by the extractor's "Execution Log" sheet
├── <BrowserName>/<Profile>/History|places.sqlite|History.db
└── Safari/Downloads.plist                     (macOS only)
```

then zipped with password `infected` and the plaintext folder is deleted, leaving only the zip on the target device. The shell/PowerShell scripts shell out to `zip`/7-Zip (PowerShell falls back to unencrypted `Compress-Archive` with a warning if 7-Zip isn't installed); the Go collector uses a pure-Go ZipCrypto implementation (`github.com/yeka/zip`, `StandardEncryption` — same encryption method 7-Zip/`zip -P` use by default, so `unzip -P infected` / `7z x -pinfected` work against either kind of output) and therefore needs no external zip tool on either platform.

The execution log's `[COLLECTED]` / `[EMPTY]` / `[NOT FOUND]` / `[ERROR]` line prefixes are a shared contract with the extractor — `extract_browser_artifacts.py`'s Execution Log sheet colour-codes rows by matching on these exact prefixes (see `_classify_fill`). If you change these prefixes in any collector, update `_classify_fill` too, and update the other collector(s) to match.

### Per-app isolation scanning (Part 2b) — macOS Containers & Windows Packages — why the prefix matters

When Part 2b scans an isolated app's own tree, every match's destination path (and its execution-log browser label) is prefixed with `Containers/<bundle-id>/` (macOS) or `Packages/<PackageFamilyName>/` (Windows), e.g. `Containers/com.microsoft.teams2/Microsoft/MSTeams/EBWebView/Default/History`. This was fixed after two real bugs, one per platform:

- **macOS**: an earlier version of the Go collector used a flat destination (just the relative path from each container's `Application Support`, no bundle-id prefix), which meant two *different* sandboxed apps that happened to share a same-named subfolder (e.g. both have `Default/History`) would silently collide and overwrite one another in the output.
- **Windows**: `collector/scan_windows.go` and `win_browser.ps1` originally scanned `AppData\Local\Packages` as part of the flat `AppData\Local` Part 2 root with no per-package handling at all, so every Store/UWP app's match got labeled the same generic `"Packages (Unknown)"` and merged together. Found via live testing: DuckDuckGo, `Microsoft.MicrosoftOfficeHub`, `MicrosoftWindows.Client.CBS`, and `MicrosoftWindows.Client.WebExperience` (the latter three embedding Edge WebView2, same pattern as Teams/EBWebView on macOS) all collapsed into one bucket, making it impossible to tell which app's history was which in the Excel output.

`collector/walk.go`'s `ScanRoot` struct carries `DestPrefix` and `Kind` fields (`Kind` is `"Sandboxed"` on macOS, `"Packaged"` on Windows — purely a log-wording label) to prevent this, plus a `SkipDirs` field so a broad root (Windows' `AppData\Local`) can exclude a subtree (`\Packages`) that's scanned separately as its own per-package `DestPrefix`ed roots instead of being double-collected under the wrong generic name — see `TestScanUnknownBrowsersDestPrefixPreventsCollision`, `TestScanUnknownBrowsersWindowsPackagesKindAndSeparation`, and `TestScanUnknownBrowsersSkipDirs` in `collector/walk_test.go` for the regression tests. `mac_browser.sh`'s Part 2b loop nests output as `Containers/$BUNDLE_ID/$REL_DIR`; `win_browser.ps1`'s Part 2b loop does the same as `Packages\$PackageFamilyName\$relDir`, both for the same reason.

`extract_browser_artifacts.py`'s `walk_folder` has a matching special case: it treats `Containers/<bundle-id>/...` or `Packages/<PackageFamilyName>/...` as `browser=<bundle-id-or-package-name>` (not the literal `Containers`/`Packages` folder) for the same collision-prevention reason, one layer up in the Excel output — see the "Extraction script" section below.

### Go collector (`collector/`)

A from-scratch Go port of the collection scripts, not a wrapper around them. Structure:

- `main.go` — orchestration: resolve hostname/timestamp/user → run Part 1 → run Part 2 → write execution log → zip → delete plaintext folder.
- `common.go` — platform-agnostic helpers: `LogBuilder` (execution log, same line format as the scripts), `isSQLite` (magic-header check), `createPasswordZip`.
- `walk.go` — platform-agnostic `collectKnownBrowser` (Part 1) and `scanUnknownBrowsers` (Part 2), both operating on the `BrowserSpec` struct and plain `filepath.Walk`.
- `scan_darwin.go` / `scan_windows.go` — Go build-tag-gated (`//go:build darwin` / `//go:build windows`) files supplying the per-platform pieces: known-browser path table, console-user detection, temp dir, OS version, and (macOS only) Safari `Downloads.plist` collection. `main.go`/`walk.go` call these through a small set of `platform*` functions — adding a new platform means implementing that same function set in a new `scan_<goos>.go` file, nothing else changes.

Because `scan_windows.go` can't be executed on a non-Windows dev machine, its correctness is verified by code review + `go vet`/`go build` under `GOOS=windows`, not by running it — keep this in mind when touching that file.

Known intentional cosmetic differences from the shell/PowerShell scripts (functionally equivalent, verified side-by-side): the Go collector reports file sizes in `KiB`/`MiB` rather than `du -sh`'s `K`/`M`, and skips creating an empty `Safari/` folder when `Downloads.plist` collection fails (the scripts always `mkdir -p` it first).

### Extraction script (`extract_browser_artifacts.py`)

Walks the collection output folder (`walk_folder`), infers browser engine from filename (`detect_db_type`: `History`→chromium, `places.sqlite`→firefox, `History.db`→safari, `Downloads.plist`→safari_downloads, `Database.sqlite`→unsupported), and runs engine-specific SQLite queries:

- **Chromium** (`downloads` + `downloads_url_chains` joined via `GROUP_CONCAT`, `chain_index 0` = original URL, rest = redirects) — full metadata (state, danger_type, MIME, referrer, etc.)
- **Firefox** (`moz_annos` / `moz_anno_attributes` / `moz_places`, filtered to the `downloads/destinationFileURI` annotation) — URL/path/timestamps only, no state/danger/MIME (not present in the schema)
- **Safari** (`Downloads.plist`, parsed with `plistlib`) — URL/path/timestamps/size, no state/danger/MIME
- **`unsupported`** (currently only macOS DuckDuckGo's `Database.sqlite`, a Core Data store) — schema not parsed. The file is still logged and surfaced as `[SKIPPED]` (in both console output and the Execution Log sheet, coloured amber like `[NOT FOUND]`/`[EMPTY]`) plus a "NOTE — N file(s) collected but not extracted" block in the summary, rather than silently vanishing — required by the "no data silently dropped" forensic-integrity rule below, since the file itself genuinely was collected, just not parsed. **Correction to a claim that used to be here:** an earlier note on this line said the Windows DuckDuckGo `History` file "parses normally" and implied that meant DuckDuckGo-Windows history was fully readable. That's misleading — see "DuckDuckGo encryption findings" below. The `History` file's schema does parse without SQL errors, but it isn't where DuckDuckGo actually stores history; `detect_db_type` doesn't even know about the real file (`browser-v1.db`) yet.

`walk_folder` also has a special case for Part 2b's per-app-isolation catches: paths starting with `Containers/<bundle-id>/...` (macOS) or `Packages/<PackageFamilyName>/...` (Windows) use that id/name as the browser name (not the literal `Containers`/`Packages` folder) — see "Per-app isolation scanning" above for why.

Every SQLite file is copied to a `.extract_tmp` sibling before opening (`_copy_db`/`_cleanup_tmp`) to avoid opening the original evidence file with a write-capable handle or hitting OS locks.

Three timestamp epochs are normalized to `YYYY-MM-DD HH:MM:SS UTC` — Chromium (WebKit microseconds since 1601-01-01), Firefox (Unix microseconds since 1970-01-01), Safari (Mac absolute seconds since 2001-01-01). Get these wrong and every timestamp in the output silently shifts by decades — there's no runtime check that would catch it.

Output is per-browser `.xlsx` (History + Downloads sheets) plus a combined `all_browsers.xlsx` (History + Downloads + Execution Log sheets, the latter merging the collection script's log with the extractor's own captured console output).

**openpyxl gotchas baked into this script — do not regress these if touching Excel-writing code:**
1. All fill/font colours must be 8-char ARGB with an `FF` alpha prefix (`"FF1F4E79"`, not `"1F4E79"`) — openpyxl 3.x otherwise defaults to `00` (fully transparent).
2. Any string cell whose value starts with `=` (e.g. `"=========="` separator lines) gets written by openpyxl as an XML formula (`<f>`). After `ws.append(...)`, check `cell.data_type == "f"` and force it back to `"s"`, or Excel throws a repair-dialog error on open.
3. Non-BMP Unicode (emoji, U+10000+) breaks Excel's XML 1.0 parser if written raw. `_sanitize()` replaces such characters with `[U+XXXX]` notation rather than dropping them — this is a deliberate forensic-integrity choice (an analyst must be able to see that a character was present, not have it silently vanish), and only ever touches the Excel output, never the source `.db`/`.sqlite`/`.plist` files.

### DuckDuckGo encryption findings — read before touching DuckDuckGo support

Both platforms' DuckDuckGo builds encrypt the actual history content. This was established through direct investigation (source code review + live Process Monitor tracing on a real Windows device over SSH), not assumption — if you're revisiting DuckDuckGo support, start here rather than re-deriving this.

**macOS** — `Database.sqlite` (Core Data store, see Part 1/Part 2b above) opens fine as SQLite; most columns are plaintext. Only `ZURLENCRYPTED`/`ZTITLEENCRYPTED` (both `BLOB`) are encrypted: ChaCha20-Poly1305 (Apple CryptoKit `ChaChaPoly`), key is a random 256-bit value in Keychain (service `"DuckDuckGo Privacy Browser Encryption Key v2"`, account `com.duckduckgo.macos.browser`, generic password, base64-encoded, `kSecAttrAccessibleWhenUnlocked`), value is `NSKeyedArchiver`-wrapped before encryption. Traced directly from DuckDuckGo's own open-source code (`github.com/duckduckgo/apple-browsers` — `EncryptionKeyStore.swift`, `EncryptedValueTransformer.swift`, `DataEncryption.swift`). Keychain ACLs are per-app-identity, not per-Unix-privilege — root does not grant access to another app's Keychain item, and a non-interactive/headless collection context will typically get `errSecInteractionNotAllowed` rather than a usable prompt. Not implemented.

**Windows** — this reverses an earlier incorrect conclusion, worth knowing about if you find old notes/commits claiming Windows DuckDuckGo history is unencrypted and readable. The reasoning at the time was sound on its own terms (the `DDGWebView\Default\History` file really is a standard, unencrypted Chromium schema) but wrong about relevance: live Process Monitor tracing (watching real file I/O from `DuckDuckGo.WebView.exe` and `DuckDuckGo.exe` while browsing) proved that file receives **zero `WriteFile` operations** — it's inert WebView2 plumbing DuckDuckGo doesn't actually use for its own History feature. The real store is `LocalState\browser-v1.db` (confirmed: `DuckDuckGo.exe` actively writes here, `-wal` sidecar timestamp matches live browsing). That file is **whole-file encrypted** — no SQLite magic header, `file` reports generic `"data"`, Shannon entropy 7.999 bits/byte (max 8.0). Algorithm/key location: **not researched** — DuckDuckGo's Windows browser isn't open source, unlike macOS, so this can't be traced the same way; would need binary analysis or live tracing of whatever Windows credential store it uses.

**Consequence for this codebase, if extending DuckDuckGo support:**
- Neither collector (`mac_browser.sh`/`scan_darwin.go` vs `win_browser.ps1`/`scan_windows.go`) currently collects `browser-v1.db` on Windows — only the (mostly useless) native `History` file. That's a real gap, not a stylistic choice.
- Even collecting `browser-v1.db` doesn't make it parseable — same "collect now, can't decrypt yet" situation as macOS `Database.sqlite`. Don't add a `detect_db_type` entry for it that implies it's readable.

### Known collection gap: `-wal`/`-shm` sidecar files aren't collected

Neither collector copies `<file>-wal`/`<file>-shm` alongside `History`/`places.sqlite`/`History.db`/`Database.sqlite`. SQLite (including Core Data, which sits on top of SQLite) can leave the most recent writes in these sidecars until a checkpoint merges them into the main file — an actively-open browser at the moment of collection is at risk of missing its newest entries entirely. Measured directly: macOS DuckDuckGo `Database.sqlite` read with vs. without its `-wal`/`-shm` siblings present showed 246 vs. 268 rows (22 entries invisible without them). Not DuckDuckGo-specific — applies to any browser open at collection time, on either platform. Identified, not fixed; the fix is straightforward (copy the sidecars whenever they exist, in both `collectKnownBrowser`/`scanUnknownBrowsers` in `walk.go` and the equivalent shell/PowerShell loops) but touches both collectors' core copy logic so hasn't been done opportunistically.

### Forensic integrity constraints (apply to any change in this repo)

- Source database files are never opened for writing, and never modified in place — collection only copies, and extraction copies-then-queries.
- No data is ever silently dropped when writing output; where a value can't be represented cleanly (e.g. non-BMP Unicode in Excel), it's replaced with a reversible notation, not discarded.
- Errors during extraction (e.g. a malformed/locked DB) must surface as visible `[ERROR]`/`ATTENTION` entries in both the console output and the Execution Log sheet, not fail silently or crash the whole run — each browser/profile is processed independently (`try`/`except` per file in `main()`).

### Manual validation

The shell/PowerShell scripts and the Python extractor have no automated tests, so validate changes to those by:
1. Running the relevant collection script (or `make build-mac && ./dist/mac_browser`) on a real machine with multiple browsers/profiles installed (or constructing a folder tree by hand matching the "Collection output contract" shape above).
2. Running `extract_browser_artifacts.py` against that output.
3. Opening the resulting `.xlsx` files in Excel/Numbers to confirm no repair-dialog errors, and spot-checking a few rows for correct timestamps and populated Downloads fields per engine.

`collector/` has real unit tests (`go test ./collector/...`) covering Part 1/Part 2/Part 2b logic (multi-profile collection, not-found/empty cases, unknown-browser path preservation, known-path exclusion, the DestPrefix collision-prevention fix, and a real password-zip round-trip) against synthetic temp-dir fixtures — run these on every change to `collector/`, they don't require real browser data or touch your actual filesystem. They complement, not replace, a real end-to-end run.

When changing anything in `collector/` that's supposed to mirror the shell/PowerShell scripts, verify equivalence directly rather than assuming it: run both against the same machine back to back, `unzip -P infected` each output, and diff the folder structure and `Script-execution-results-*.txt` contents (ignoring the timestamp/size-formatting differences noted above). Delete both test outputs afterward — they contain real local browser history.

Always run `gofmt -l .`, `go vet ./...`, `GOOS=windows GOARCH=amd64 go vet ./...`, and `go test ./collector/...` after touching `collector/` — the Windows-tagged file can't be built/run by accident on macOS otherwise, so `go vet` under `GOOS=windows` is the only compile-time check it gets in this dev environment.
