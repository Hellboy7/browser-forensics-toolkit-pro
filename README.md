# Browser Forensics Toolkit

A toolkit for collecting and extracting browser history and download artifacts from macOS and Windows devices. Designed for forensic analysts and incident responders.

---

## Scripts Overview

| Script | Platform | Purpose |
|---|---|---|
| `mac_browser.sh` | macOS | Collects browser history + download artifacts, generates execution log |
| `win_browser.ps1` | Windows | Collects browser history + download artifacts, generates execution log |
| `extract_browser_artifacts.py` | macOS / Windows | Extracts **browsing history + downloads** → Excel (.xlsx) output with Execution Log sheet |

---

## Go Collector (single-executable alternative)

`collector/` is a Go port of the **collection** step (`mac_browser.sh` / `win_browser.ps1`), compiled into a single native binary per platform — no bash/PowerShell knowledge, execution-policy flags, or (on Windows) 7-Zip installation required. It produces the same output structure, execution log format, and password-protected zip (`infected`) as the shell/PowerShell scripts, verified against them directly.

Build with `make` (see [Makefile](Makefile)):

```bash
make build-mac       # → dist/mac_browser
make build-windows   # → dist/win_browser.exe   (cross-compiled from any OS, no Windows toolchain needed)
make build-all        # both
make clean             # remove dist/
```

Copy the single binary (`dist/mac_browser` or `dist/win_browser.exe`) to the target device, `cd` into wherever you placed it, then run it directly — no arguments, no setup:

```bash
./mac_browser
```

```powershell
./win_browser.exe
```

The shell/PowerShell scripts remain the reference implementation and still work standalone; the Go collector is an alternative distribution format for the same Part 1 (known browsers) + Part 2 (unknown browser scan) + execution log + password-zip workflow described below. Extraction (`extract_browser_artifacts.py`) is unchanged and still runs against either collector's output.

---

## How It Works

### Step 1 — Collection (on target device)

Run the collection script on the target device. It:

- Collects history files from **known browsers** (Part 1 — fast, precise)
- Automatically detects and collects **unknown/new browsers** via a broad SQLite scan (Part 2 — catches anything missed)
- Preserves **all browser profiles** per browser (e.g. Chrome Default, Profile 1, Profile 2)
- Collects **Safari `Downloads.plist`** alongside `History.db` (macOS only)
- Generates a **`Script-execution-results-<timestamp>.txt`** log inside the output folder documenting every file collected, every browser not found, and any errors
- Creates a **password-protected zip** (`hostname_timestamp.zip`) in the temp folder
- Deletes the plain folder — only the zip remains on the device

### Step 2 — Transfer

Copy the zip from the device to your forensic workstation. Then delete the zip and the collection script from the device (see [Cleanup](#cleanup-after-collection)).

### Step 3 — Extraction (on analyst machine)

Unzip and run the extractor against the output folder:

```bash
# macOS
unzip -P infected /tmp/hostname_timestamp.zip -d ./output

# Windows
Expand-Archive -Path "C:\Windows\Temp\hostname_timestamp.zip" -DestinationPath "C:\output"
# Or use 7-Zip: 7z x -pinfected hostname_timestamp.zip -o"C:\output"
```

---

## Supported Browsers

### Part 1 — Known Browsers (hardcoded paths)

| Browser | Engine | macOS | Windows | History | Downloads |
|---|---|---|---|---|---|
| Google Chrome | Chromium | ✅ | ✅ | ✅ | ✅ Full metadata |
| Microsoft Edge | Chromium | ✅ | ✅ | ✅ | ✅ Full metadata |
| Brave | Chromium | ✅ | ✅ | ✅ | ✅ Full metadata |
| Chromium | Chromium | ✅ | ✅ | ✅ | ✅ Full metadata |
| Opera | Chromium | ✅ | ✅ | ✅ | ✅ Full metadata |
| Vivaldi | Chromium | ✅ | ✅ | ✅ | ✅ Full metadata |
| Arc | Chromium | ✅ | — | ✅ | ✅ Full metadata |
| Firefox | Firefox | ✅ | ✅ | ✅ | ⚠️ URL + path only |
| Safari | Safari | ✅ | — | ✅ | ⚠️ URL + path + size |
| DuckDuckGo (macOS) | Core Data (custom) | ✅ | — | ⚠️ Collected, not yet parsed | ⚠️ Collected, not yet parsed |
| DuckDuckGo (Windows) | Chromium (WebView2) | — | ✅ *(via Part 2b, see below)* | ✅ Full metadata | ✅ Full metadata |

> **DuckDuckGo note:** the macOS and Windows builds are unrelated under the hood. macOS: history/downloads live in a Core Data SQLite store (`Database.sqlite`) under `~/Library/Containers/com.duckduckgo.macos.browser/...` (App Sandbox), not a Chromium/Firefox/Safari-shaped schema — the collectors reliably collect the file untouched, but `extract_browser_artifacts.py` doesn't parse its schema; it shows up flagged as `[SKIPPED]` in the Execution Log with a note to inspect it manually (`sqlite3 Database.sqlite`). Windows: DuckDuckGo embeds Edge WebView2, so its history is a **standard Chromium `History` file** at `Packages\DuckDuckGo.DesktopBrowser_<id>\LocalState\DDGWebView\Default\History` — caught automatically by Part 2b below and parses normally, no special-casing needed.

### Part 2 — Unknown / New Browsers (automatic detection)

Any browser not in the known list is automatically detected by scanning the Application Support (macOS) or AppData (Windows) directories for SQLite databases named `History`, `places.sqlite`, or `History.db`. The SQLite magic header is verified before copying. Full relative paths are preserved (e.g. `Zoho/Ulaa/Default Work/History`).

Examples caught by Part 2: MullvadBrowser, Zoho Ulaa, Vivaldi Snapshot, any newly released Chromium-based browser.

**Part 2b, per-app isolation:** some apps run in their own isolated data folder that Part 2's regular scan roots don't reach:

- **macOS** — App Sandbox apps (like DuckDuckGo) store their real data under `~/Library/Containers/<bundle-id>/Data/Library/Application Support/`. Part 2b scans each sandboxed app's own `Application Support` tree the same way as Part 2, nesting matches under `Containers/<bundle-id>/...` in the output (and in the Excel output's browser grouping) so different sandboxed apps never collide.
- **Windows** — Store/UWP-packaged apps store their real data under `AppData\Local\Packages\<PackageFamilyName>\...`. Part 2b scans each package's own folder the same way, nesting matches under `Packages\<PackageFamilyName>\...` for the same collision-safe reason. Real example caught this way: DuckDuckGo, plus several Microsoft system apps that embed Edge WebView2 (`Microsoft.MicrosoftOfficeHub`, `MicrosoftWindows.Client.CBS`, `MicrosoftWindows.Client.WebExperience`) — without this, all of them collapsed into one generic, unusable `Packages` bucket.

This is also how embedded Electron/WebView2 browser histories inside other isolated apps (e.g. Microsoft Teams' `EBWebView` on macOS, under its own Container) get caught automatically.

---

## Downloads Data — What Is Available Per Browser

Downloads data availability varies by browser engine. The extractor surfaces everything available from each source.

### Chromium-based (Chrome, Edge, Brave, Vivaldi, Opera, Arc, Chromium, unknown Chromium browsers)

Full metadata from the `downloads` + `downloads_url_chains` tables in the `History` SQLite file:

| Column | Notes |
|---|---|
| File Name | Base name of downloaded file |
| Save Path | Full local path where file was saved |
| Download URL | Original download URL |
| Redirect URL | Full redirect chain (if any), separated by ` → ` |
| Start Time / End Time | UTC timestamps |
| File Size (bytes) | Total bytes |
| State | Numeric code — see **State Reference** below |
| Danger Type | Numeric code — see **Danger Type Reference** below |
| MIME Type | Content type reported by server |
| Tab URL | URL of the page the download was initiated from |
| Referrer | HTTP referrer |
| Opened | Whether the file was opened after download |
| Triggered By Extension | Browser extension that triggered the download (if any) |

#### State Reference

| Value | Meaning |
|---|---|
| 0 | In Progress |
| 1 | Complete |
| 2 | Cancelled |
| 3 | Interrupted |
| 4 | Unknown |

#### Danger Type Reference

| Value | Meaning |
|---|---|
| 0 | Safe |
| 1 | Dangerous |
| 2 | Dangerous URL |
| 3 | Dangerous Content |
| 4 | Uncommon |
| 5 | Uncommon |
| 6 | User Validated |
| 7 | Dangerous Host |
| 8 | Potentially Unwanted |
| 9 | Allowlisted |
| 10 | Scanning |
| 11 | Blocked — Password Protected |
| 12 | Blocked — Too Large |
| 13 | Blocked — Sensitive |
| 14 | Blocked — Unsupported Type |

### Firefox

Limited data from the `moz_annos` table in `places.sqlite`. Only the `downloads/destinationFileURI` annotation is available:

| Available | Not available |
|---|---|
| Download URL, Save Path, Start Time, End Time | State, Danger Type, MIME Type, Tab URL, Referrer, Opened, Extension |

### Safari

Data from `Downloads.plist` (binary plist, parsed with Python `plistlib`):

| Available | Not available |
|---|---|
| Download URL, Save Path, Start Time, End Time, File Size | State, Danger Type, MIME Type, Tab URL, Referrer, Opened, Extension |

> **Forensic note:** If `Downloads.plist` is collected but contains 0 entries, it means Safari's download history was **cleared by the user**. The file's presence in the collection is still significant — it confirms the plist file existed and was accessible at the time of collection.

---

## Usage

### macOS Collection

```bash
chmod +x mac_browser.sh
./mac_browser.sh
```

**Output:** `/tmp/<hostname>_<timestamp>.zip`  
**Password:** `infected`  
**Also inside the zip:** `Script-execution-results-<timestamp>.txt`

---

### Windows Collection

```powershell
powershell.exe -ExecutionPolicy Bypass -File win_browser.ps1
```

**Output:** `C:\Windows\Temp\<hostname>_<timestamp>.zip`  
**Password:** `infected` (requires 7-Zip; falls back to unencrypted `Compress-Archive` if 7-Zip is not installed, with a warning)  
**Also inside the zip:** `Script-execution-results-<timestamp>.txt`

---

### Collection Output Structure

After unzipping, the folder contains:

```
hostname_timestamp/
├── Script-execution-results-<timestamp>.txt   ← execution log (see below)
├── Chrome/
│   └── Profile 2/
│       └── History
├── Brave/
│   └── Default/
│       └── History
├── Firefox/
│   └── 2qiledim.default-release/
│       └── places.sqlite
├── Safari/
│   ├── Safari/
│   │   └── History.db
│   └── Downloads.plist                        ← macOS only
├── Zoho/                                      ← caught by Part 2
│   └── Ulaa/
│       ├── Default/
│       ├── Default Work/
│       ├── Default Kids/
│       └── Default Developer/
│           └── History
└── MullvadBrowser/                            ← caught by Part 2
    └── Profiles/
        └── abc.default-release/
            └── places.sqlite
```

---

### Execution Log (`Script-execution-results-<timestamp>.txt`)

Every collection run generates a plain-text log inside the zip. It documents:

- Collection timestamp (UTC), Unix timestamp, hostname, logged-in user, OS version
- `[COLLECTED]` — every file successfully copied, with browser name, profile, full source path, and file size
- `[EMPTY]` — browsers that were installed but had no history files (e.g. Opera freshly installed)
- `[NOT FOUND]` — browsers checked but not installed on the device
- `[ERROR]` — any copy failures
- Summary: total files collected, errors, not found, completion time

This log is also embedded as the **"Execution Log" sheet** in `all_browsers.xlsx`.

---

### Data Extraction — Excel output (history + downloads)

**Requirements:** Python 3.x + `openpyxl`

```bash
pip install openpyxl
python3 extract_browser_artifacts.py ./output/hostname_timestamp/
```

**Excel output** is saved to `./output/hostname_timestamp/excel/`:

```
excel/
├── Brave.xlsx            ← History sheet + Downloads sheet
├── Chrome.xlsx
├── Edge.xlsx
├── Firefox.xlsx
├── Safari.xlsx
├── MullvadBrowser.xlsx
├── Zoho.xlsx
└── all_browsers.xlsx     ← History + Downloads + Execution Log (all browsers combined)
```

**Per-browser Excel sheets:**

| Sheet | Columns |
|---|---|
| History | Profile \| Visit Time \| Title \| URL \| Visit Count |
| Downloads | Profile \| File Name \| Save Path \| Download URL \| Redirect URL \| Start Time \| End Time \| File Size \| State \| Danger Type \| MIME Type \| Tab URL \| Referrer \| Opened \| Triggered By Extension |

**`all_browsers.xlsx` sheets:**

| Sheet | Contents |
|---|---|
| History | Browser \| Profile \| Visit Time \| Title \| URL \| Visit Count — all browsers combined |
| Downloads | Browser \| Profile \| + all download columns — all browsers combined |
| Execution Log | Section 1: full contents of `Script-execution-results-<timestamp>.txt` / Section 2: extraction script output — colour coded by status |

---

## Timestamp Conversion

All timestamps are converted to human-readable UTC: `YYYY-MM-DD HH:MM:SS UTC`

| Browser Engine | Format | Epoch |
|---|---|---|
| Chromium (Chrome, Edge, Brave, etc.) | Microseconds | 1601-01-01 (WebKit epoch) |
| Firefox / MullvadBrowser | Microseconds | 1970-01-01 (Unix epoch) |
| Safari | Seconds | 2001-01-01 (Mac absolute time) |

---

## Forensic Data Integrity

### Source data is never modified

The collection scripts only **copy** files — the original browser databases on the device are never opened for writing. The extraction scripts copy each SQLite file to a temporary location before querying it, then delete the copy. The source `.db` files in the collection zip are the authoritative artifacts and are always preserved intact.

### Unicode characters in page titles

Browser page titles can contain emoji and other supplementary Unicode characters (e.g. 🔥 💥 📌). This is common in titles from video platforms, social media, and news sites. The extractor **replaces them with Unicode codepoint notation** — for example `🔥` becomes `[U+1F525]` — rather than silently dropping them. This means:

- The analyst sees exactly which characters were present
- No evidence is silently lost
- The original character can be looked up by codepoint if needed
- The source SQLite file always contains the original unmodified title

This only affects **page titles**. URLs are never affected — browsers percent-encode all non-ASCII characters in URLs (e.g. `🔥` → `%F0%9F%94%A5`).

---

## Notes

### macOS — Safari & Full Disk Access

Safari's `History.db` and `Downloads.plist` are protected by macOS privacy controls. The script must be run with root privileges or as a user with Full Disk Access granted to Terminal.

To grant Full Disk Access to Terminal:  
**System Settings → Privacy & Security → Full Disk Access → Enable Terminal**

> On managed/corporate Macs where Full Disk Access is restricted by IT policy, Safari collection will only work if the script is executed via an authorized remote management tool that already has Full Disk Access.

### Remote / System-context Execution

Both collection scripts detect the logged-in console user automatically, regardless of whether they run as root (macOS) or SYSTEM (Windows):

- **macOS:** `stat -f "%Su" /dev/console`
- **Windows:** `Win32_ComputerSystem.UserName` → `quser` → `explorer.exe` process owner (three-fallback chain)

This ensures the correct user profile is targeted even when the script is executed remotely under an elevated account.

### Windows — 7-Zip Requirement for Password Protection

The Windows script uses **7-Zip** to create a password-protected zip. If 7-Zip is not installed, it falls back to `Compress-Archive` (no password, prints a warning). Install 7-Zip on the target device before collection if password protection is required.

### Embedded Browser WebViews (Windows)

The Windows script also captures browser histories from Electron-based and WebView-embedded apps (e.g. Microsoft Teams, Slack, VS Code). These are valid forensic artifacts and are included intentionally.

### Two-Part Browser Detection

The collection scripts use a two-part approach to ensure no browser is missed:

- **Part 1 (known paths):** Directly targets hardcoded paths for Chrome, Edge, Brave, Firefox, Safari, Opera, Vivaldi, Arc. Fast and precise.
- **Part 2 (broad scan):** Scans the full Application Support / AppData directory (up to 4–5 levels deep) for files named `History`, `places.sqlite`, or `History.db`. Verifies the SQLite magic header before copying. Catches any browser not in Part 1. Full relative paths are preserved so the analyst can identify the browser from the folder structure.

Exclusion patterns use trailing slashes (e.g. `"Microsoft Edge/"`) so they do not accidentally block related variants (e.g. `"Microsoft Edge Beta"`).

---

## Known Issues & Blockers

### DuckDuckGo history is encrypted on both macOS and Windows — reading it is currently not possible

This was investigated in depth, including live tracing on a real Windows device. Both platforms encrypt the actual history content, but the encryption mechanism is completely different on each, and the Windows finding in particular reverses an earlier (incorrect) assumption in this project's own history — worth reading in full if you're picking this up fresh.

**macOS — field-level encryption, key location known**

DuckDuckGo's macOS build (open source: `github.com/duckduckgo/apple-browsers`) stores history in a Core Data SQLite store (`Database.sqlite`) under `~/Library/Containers/com.duckduckgo.macos.browser/...`. The file collects and opens fine — most columns (`ZLASTVISIT`, `ZNUMBEROFTOTALVISITS`, `ZNUMBEROFTRACKERSBLOCKED`, etc.) are plain, readable data. Only `ZURLENCRYPTED`/`ZTITLEENCRYPTED` are encrypted, field-by-field:

- **Algorithm**: ChaCha20-Poly1305 (Apple CryptoKit, `ChaChaPoly.seal`/`.open`)
- **Key**: random 256-bit symmetric key, generated on first run, stored in macOS Keychain — service `"DuckDuckGo Privacy Browser Encryption Key v2"`, account `com.duckduckgo.macos.browser`, generic password, base64-encoded, `kSecAttrAccessibleWhenUnlocked`
- **Wrapper format**: value is `NSKeyedArchiver`-serialized before encryption, so decryption also requires unarchiving the plaintext afterward

Decryption is theoretically buildable — the algorithm and key location are both known — but requires extracting the Keychain item **on the live target device**, which has its own complications: Keychain access control is per-app-identity (not per-Unix-privilege — root/admin does not bypass this), and an unattended/headless collection context (e.g. EDR remote response with no interactive session) will likely hit `errSecInteractionNotAllowed` rather than get a usable prompt. Not attempted; this repo currently just collects the file and flags it `[SKIPPED]`.

**Windows — different mechanism entirely, and a wrong assumption corrected**

DuckDuckGo's Windows build embeds Edge WebView2, storing a native Chromium-schema `History` file at `Packages\DuckDuckGo.DesktopBrowser_<id>\LocalState\DDGWebView\Default\History`. An earlier pass through this investigation concluded this file was unencrypted (plain `LONGVARCHAR` columns, no encryption markers) and therefore fully readable — **that conclusion was wrong**, not because the schema observation was incorrect, but because that file turns out not to be where DuckDuckGo actually stores the history it shows you.

Confirmed via live Process Monitor tracing on a real device (watching file I/O while browsing): DuckDuckGo opens, locks, and reads `DDGWebView\Default\History` repeatedly — but performs **zero `WriteFile` operations** on it during real browsing. It's vestigial WebView2 plumbing, not the actual data store.

The real history lives in a separate, custom file: `LocalState\browser-v1.db` (confirmed via the same trace — `DuckDuckGo.exe`, the main process, actively writes here). This file is **fully encrypted at the whole-file level**, not just specific fields:

- No `SQLite format 3` header — `file browser-v1.db` reports generic `"data"`
- Shannon entropy measured at 7.999 bits/byte (max possible 8.0) — statistically indistinguishable from random noise, the standard signature of encrypted content
- Algorithm and key storage location: **unresearched** — unlike macOS, DuckDuckGo's Windows browser source isn't public, so this would need to start from scratch (e.g. binary analysis, or watching Keychain-equivalent DPAPI/Credential Manager access during the same kind of live trace)

**Practical implications for this toolkit:**
- The collectors currently grab `DDGWebView\Default\History` on Windows — this should be **collected in addition to**, not instead of, `browser-v1.db` (+ its `-wal`/`-shm`), since we don't yet parse either, but only `browser-v1.db` is the real data.
- `browser-v1.db` collection is **not yet implemented** in either the Go collector or `win_browser.ps1` — this is open work, not done.
- Even once collected, `browser-v1.db` is just as unreadable as macOS's `Database.sqlite` — collect now, decrypt later (or never) is the applicable principle, same as documented above for macOS.

### `-wal`/`-shm` sidecar files are not collected — real, measured data-completeness gap

SQLite (and Core Data, which uses SQLite underneath) can leave the most recent writes sitting in `-wal`/`-shm` sidecar files rather than the main database file, until a checkpoint merges them. Neither collector currently grabs these sidecars — only the main `History`/`places.sqlite`/`History.db`/`Database.sqlite` file.

**Measured impact:** on macOS, comparing the same DuckDuckGo `Database.sqlite` read with vs. without its `-wal`/`-shm` siblings present showed **246 vs. 268 rows** — 22 recent history entries invisible without the sidecars. This is not DuckDuckGo-specific: any browser that happens to be actively open at the exact moment of collection is at risk of the same gap, on either platform. It just showed up most clearly for DuckDuckGo in testing because it was the one actively-open app at the time.

**Status:** identified and measured, **not yet fixed**. The fix would be straightforward — copy `<file>-wal` and `<file>-shm` alongside every collected database, when they exist — but hasn't been implemented in either the Go collector or the shell/PowerShell scripts yet.

---

## Cleanup After Collection

Once the zip has been copied to your forensic workstation, delete both the **artifact zip** and the **collection script** from the target device.

**macOS:**
```bash
rm -f "/tmp/hostname_timestamp.zip"
rm -f "/path/to/mac_browser.sh"
```

**Windows:**
```powershell
Remove-Item -Path "C:\Windows\Temp\hostname_timestamp.zip" -Force
Remove-Item -Path "C:\path\to\win_browser.ps1" -Force
```

> Leaving scripts or artifacts on the device after collection is a security risk. Always clean up once collection is complete.

---

## File Structure

```
browser-forensics-toolkit/
├── mac_browser.sh        # macOS collection script
├── win_browser.ps1       # Windows collection script
├── extract_browser_artifacts.py     # Python extractor — history + downloads → Excel (.xlsx)
└── README.md
```

---

## Disclaimer

This toolkit is intended for **authorized forensic investigations and incident response** only. Always ensure you have proper authorization before collecting data from any device.
