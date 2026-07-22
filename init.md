# Project History

This document preserves the design decisions, bug history, and reasoning behind this toolkit, reconstructed from the original Claude Desktop chat session (Apr 22 – Apr 28, 2026) before that chat export was deleted. It exists so future work isn't re-deriving decisions that were already made — and re-argued — once.

## Origin and evolution

Started as a one-off question ("how to find ipaddress of my device") and a simple bash script to list browser `History.db` files on macOS. Iterated in this order:

1. Single-purpose "find history files" script → too slow, output unreadable.
2. Rewritten as clean two-part detection (known browsers + broad unknown-browser scan) — this became the permanent architecture (see [CLAUDE.md](CLAUDE.md)).
3. Added: copy to `/tmp/<hostname>_<timestamp>` staging folder → password-protected zip (`infected`) → delete plaintext folder.
4. Added Windows equivalent (`win_browser_collection.ps1`), tested via CrowdStrike RTR (root/SYSTEM execution context).
5. Added Python extraction script (`extract_browser_history.py`, later superseded — see below) to convert collected `.db` files to CSV.
6. Pushed to a public GitHub repo: `Hellboy7/browser-forensics-toolkit` (the "basic" version — intentionally left untouched, still exists as a lightweight alternative).
7. After real analysts used the basic toolkit, feedback came back asking for **downloads** (not just history) and **Excel** output instead of CSV, plus execution logs baked into the collection scripts themselves. This became a second, separate GitHub repo — **`Hellboy7/browser-forensics-toolkit-pro`** (this repo) — specifically so the basic repo could stay simple for people who just want history in CSV form.

The "pro" repo is what's in this directory today: `mac_browser_collection.sh`, `win_browser_collection.ps1`, `extract_browser_artifacts.py` (history + downloads → Excel with an Execution Log sheet), `README.md`.

## Decisions worth knowing the "why" for

- **Known vs. unknown browser split, not a flat list.** The user explicitly wanted a forensic guarantee that *no* browser gets missed, including ones that don't exist yet at the time the script is written. Hardcoded paths alone were rejected early on for this reason — the broad SQLite-scan fallback (Part 2) is not an optimization, it's the actual safety net.
- **Full relative path preserved for unknown browsers**, not just a generic "Unknown" bucket. Concrete trigger: Zoho's browser "Ulaa" was initially collapsing to `Zoho/Default/History`, losing the fact that "Ulaa" was the actual browser name and that it had 5 distinct profiles (`Default`, `Default Work`, `Default Kids`, `Default Developer`, `Default Open Season`). Fixed on both platforms by preserving the full relative directory path from the scan root.
- **MullvadBrowser and Vivaldi Snapshot are deliberately treated as "unknown"**, not added to the known-browser list, even though their paths were known. The user wanted them to keep exercising the Part 2 fallback path rather than special-casing every Chromium fork.
- **Console-user detection instead of `$HOME`.** Discovered the hard way: running as root over CrowdStrike RTR, `$HOME` resolves to `/var/root`, so Safari's `History.db` was silently never found. Fixed with `stat -f "%Su" /dev/console` (macOS) and a three-fallback chain (Windows). This is why the scripts explicitly resolve the console user before building any paths, even when that adds complexity.
- **Safari requires Full Disk Access.** Not fixable in-script — noted in the README as an operational prerequisite (grant FDA to Terminal, or run via a remote-management tool that already has it).
- **Excel non-BMP Unicode handling is `[U+XXXX]` notation, not silent drop.** This was directly challenged by the user: *"does the truncation sanitizer... impact the data removal/modification to the artifacts collected? ... analyst should not miss potential evidence."* The first implementation silently dropped emoji from page titles to avoid Excel XML corruption; it was rejected specifically because forensic output must never lose information without a visible trace. The fix (`_sanitize()` in `extract_browser_artifacts.py`) keeps every character's presence visible via codepoint notation, and only ever touches the Excel write path — the source `.db` files are never modified either way. This constraint should be treated as a hard requirement for any future change to the extractor's output formatting, not just a nice-to-have.
- **Two GitHub repos, kept deliberately separate.** `browser-forensics-toolkit` (basic, CSV) and `browser-forensics-toolkit-pro` (this repo, Excel + downloads). The user was explicit more than once: do not touch the basic repo when working on pro, and vice versa.
- **README has no vendor-specific references.** CrowdStrike RTR was the actual internal testing/deployment path throughout development, but all CrowdStrike-specific instructions were stripped from the public README before the first GitHub push, since the repo is public and other analysts may use different EDR/remote-execution tooling.

## Bugs fixed (root cause, not just symptom)

| Symptom | Root cause | Fix |
|---|---|---|
| Zip unzips into a folder literally named `tmp` | `zip -j` was stripping directory structure | `cd /tmp && zip -r` so the zip root is the `hostname_timestamp` folder itself |
| Plaintext folder not deleted after zipping (Windows) | `Remove-Item` fails silently in some remote-execution contexts | Added `cmd /c rmdir /s /q` as a fallback after `Remove-Item` |
| Safari `history_items` query error (`no such column: i.title`) | `title` lives on `history_visits`, not `history_items`, in Safari's schema | Query `v.title` instead of `i.title` |
| Double `0` printed in the collection log summary | `grep -c` exits with status 1 (not just prints 0) when the match count is zero, so a `\|\| echo 0` fallback fired *in addition to* the real `0` | Removed the `\|\| echo 0` — `grep -c` always prints a count regardless of exit status |
| `all_browsers.xlsx` triggers Excel's "we found a problem" repair dialog | Three independent bugs stacked: (1) non-BMP emoji in titles as raw UTF-8, (2) 6-char hex colours defaulting to transparent alpha in openpyxl 3.x, (3) log lines starting with `=` (separator lines like `==========`) being auto-interpreted by openpyxl as spreadsheet formulas | (1) `[U+XXXX]` notation via `_sanitize()`, (2) switched every colour constant to 8-char ARGB with an `FF` prefix, (3) force `cell.data_type` back to `"s"` after any append where openpyxl guessed `"f"` |
| Extractor's Zoho/Ulaa output only showing 3 of 5 known profiles | Two of the five profile `History` files were empty/zero-row databases, not a script bug | Confirmed as expected — not a defect, just sparse source data |

## Things intentionally *not* pursued

- No CI, package manifest, or automated test suite exists for this repo — every validation cycle in the original session was manual (run script → inspect zip/Excel output → report back). If you add automation later, that's new scope, not a restoration of something that used to exist.
- `extract_browser_history.py` (the original CSV-only extractor from the basic repo) was explicitly *not* to be modified while building `extract_browser_artifacts.py` — a clean separate script was written from scratch instead. That CSV script isn't part of this repo at all.

---

## Chapter 2: Go collector, the Windows "Packages" bug, and the DuckDuckGo encryption investigation

Picks up in a later session (2026-07), working in Claude Code rather than Claude Desktop, on this same repo after chat history from Chapter 1 was reconstructed into this file and `CLAUDE.md`.

### Origin and evolution

1. User wanted the collector distributed as a single native executable per platform, and asked to learn the underlying concepts (`make`, Go cross-compilation) interactively before building anything — several turns were spent on hands-on Makefile/Go practicals before any real code was written. This pacing preference held throughout: prefer a proof-of-concept step before a full build, confirm scope before big changes.
2. Built `collector/` from scratch in Go — not a wrapper around the shell/PowerShell scripts, a full independent port, verified byte-for-byte equivalent against them by running both back to back on a real Mac.
3. Renamed the scripts/binaries for brevity per user request, but explicitly **keeping "browser" in every name** (`mac_browser.sh`, `win_browser.ps1`, `dist/mac_browser`, `dist/win_browser.exe`) — the user's own words: "browser keyword, I will know this is browser forensics." Don't drop that in a future rename.
4. User independently found real bugs through actual field testing (installing DuckDuckGo, testing on real Mac + Windows devices via CrowdStrike RTR), not synthetic testing — this is the same pattern as Chapter 1's original development. Every fix in this chapter traces back to something observed on a real device, not a hypothetical.

### Decisions worth knowing the "why" for

- **The Go collector is an alternative distribution format, not a replacement.** `mac_browser.sh`/`win_browser.ps1` remain the reference implementation; both are kept in sync deliberately (see CLAUDE.md's "must be kept in sync" language). Don't let the Go collector drift ahead without mirroring fixes back to the scripts, or vice versa — this has already been the source of one near-miss (the Windows Packages fix had to be applied in three places: `scan_windows.go`, `win_browser.ps1`, and `extract_browser_artifacts.py`).
- **Pure-Go password zip (`github.com/yeka/zip`, `StandardEncryption`) instead of shelling out to 7-Zip.** Deliberate choice beyond just "port the logic" — it removes the Windows-only 7-Zip dependency the original PowerShell script had, a genuine improvement discovered while porting, not requested by the user but kept because it strictly improves on the original.
- **`ScanRoot`'s `Kind`/`DestPrefix`/`SkipDirs` fields are deliberately generic**, not `IsSandboxed bool`. First built for macOS Containers, then immediately reused for Windows Packages without needing a redesign — this generality is worth preserving if a third per-app-isolation mechanism ever shows up (e.g. some future container runtime).
- **Test folders with real collected browser history must never be committed or left lying around.** Multiple times during this session, real test collection folders (containing the user's actual browsing history) ended up sitting in the repo directory or `/tmp`; each time they were explicitly cleaned up after use. Treat any `*_<timestamp>/` folder or loose `History`/`Database.sqlite` file found in the repo root as transient test output to be deleted, never added to git.
- **When a live device is available, verify — don't extrapolate from one file's schema.** The single biggest lesson of this chapter: an earlier, reasonable-sounding conclusion ("Windows DuckDuckGo history is unencrypted because the History file's columns are plain LONGVARCHAR") was wrong, not because the observation was false, but because it was the wrong file. It took live Process Monitor tracing on the real device to find the actual `browser-v1.db` store. If a future investigation can get live device access (SSH, RTR, whatever), prefer that over static file inspection whenever the stakes of being wrong are more than cosmetic.

### Bugs fixed (root cause, not just symptom)

| Symptom | Root cause | Fix |
|---|---|---|
| Windows Store/UWP apps (DuckDuckGo, Office Hub, Windows Client CBS/WebExperience) all collapsed into one generic `"Packages (Unknown)"` label and one merged `Packages.xlsx` | Part 2's unknown-browser naming took the first path component relative to the scan root, which for anything under `AppData\Local\Packages\...` is always literally `"Packages"` — never special-cased, unlike macOS's `Containers` handling which already existed | Generalized the macOS `DestPrefix` mechanism (originally Containers-only) to also enumerate `Packages\<PackageFamilyName>` as individual per-package scan roots, with a `SkipDirs` field so the broad `AppData\Local` scan excludes `\Packages` instead of double-collecting it under the wrong name. Fixed in `collector/walk.go`+`scan_windows.go`, `win_browser.ps1`, and `extract_browser_artifacts.py`'s `walk_folder`. Confirmed fixed against real collected data from the user's Windows test device. |
| `make build-all` failed with `getcwd: Operation not permitted` specifically inside Claude Desktop's embedded terminal, but worked fine in the regular macOS Terminal app | Claude (the desktop app process) didn't have Full Disk Access to `~/Documents` — a macOS TCC permission gate that applies per-application, not per-shell | User added Claude to System Settings → Privacy & Security → Full Disk Access, then fully quit/reopened the app |
| SSH to the Windows test device (`10.33.77.129`) worked from macOS's own Terminal but was flaky (75% packet loss) or non-functional from Claude's environment | Claude (the desktop app) didn't have the macOS **Local Network** permission, a separate TCC gate specifically for reaching private/local IP ranges (10.x/192.168.x), independent of general internet access | User granted Local Network permission to Claude in System Settings; ping went from 75% packet loss to 0% immediately |
| Process Monitor's `/OpenLog /SaveAs` CSV conversion silently failed (no file produced, or later "file was not closed cleanly ... is corrupt") when run over SSH | Procmon's conversion step needs an actual interactive desktop session/window station; SSH connections on Windows land in the non-interactive Session 0 by default. A scheduled-task workaround to run it in the interactive session was attempted but correctly blocked by a safety guardrail (unapproved persistence mechanism) | User ran the capture-start, capture-stop, and CSV-conversion commands directly in their own interactive PowerShell window on the Windows machine instead of through the SSH session; only the read-only analysis (grep/filter on the resulting CSV) was done remotely over SSH |

### The DuckDuckGo encryption investigation, in order

This deserves its own record since it was a long, multi-step, evidence-driven investigation rather than a single fix — see also the "DuckDuckGo encryption findings" section in `CLAUDE.md` and "Known Issues & Blockers" in `README.md` for the technical writeup. The sequence, for context on how the conclusion was actually reached (useful if someone questions or wants to extend the finding later):

1. User reported DuckDuckGo history missing from Excel output on macOS. Traced to `Database.sqlite` being a Core Data store (not Chromium/Firefox/Safari schema) — already correctly flagged `[SKIPPED]` by the extractor, working as designed.
2. Deeper question asked: why not just parse it? Direct SQLite inspection showed the schema itself, revealing `ZURLENCRYPTED`/`ZTITLEENCRYPTED` BLOB columns — genuinely encrypted, not just an unwritten parser.
3. Researched the exact mechanism by cloning DuckDuckGo's public macOS source (`github.com/duckduckgo/apple-browsers`) rather than guessing — found the precise algorithm (ChaCha20-Poly1305) and Keychain key location in `EncryptionKeyStore.swift`/`DataEncryption.swift`.
4. Tested whether admin/root privilege (as would be available via CrowdStrike RTR) bypasses Keychain access control — reasoned through why it doesn't (per-app-identity ACLs, not Unix privilege), then attempted to verify live. Two attempts to actually read the Keychain item were correctly blocked by safety guardrails (credential materialization / credential exploration) — conclusion stands on the architectural reasoning, not on demonstrated Keychain extraction.
5. User asked the same question for Windows. Initial answer (based on the file's schema alone — plain `LONGVARCHAR` columns, no BLOB/encryption markers) was that Windows was *not* encrypted. **This was wrong**, discovered later.
6. User then independently tested collection on the live Windows device and reported the collected `History` file was empty despite visible real browsing history (screenshot evidence). Initial hypothesis: uncommitted WAL data (SQLite `-wal`/`-shm` sidecars). Tested directly (quit DuckDuckGo, waited, re-collected) — row count stayed at zero, disproving that hypothesis.
7. Set up SSH access to the Windows device (with the two TCC-permission bugs above needing to be resolved first) specifically to get live diagnostic capability rather than keep guessing from static files.
8. Ran a live Process Monitor capture while the user browsed to a new page, then filtered the ~139MB capture down remotely via SSH. This proved the `History` file receives zero `WriteFile` operations — and separately found `DuckDuckGo.exe` actively writing to a previously-unknown file, `browser-v1.db`.
9. Copied `browser-v1.db` back and confirmed via raw byte inspection (no SQLite header) and Shannon entropy (7.999 bits/byte) that it's fully encrypted — reversing the earlier "Windows is not encrypted" conclusion. Algorithm/key location unresearched (DuckDuckGo's Windows browser isn't open source).

### Things intentionally *not* pursued (this chapter)

- **`-wal`/`-shm` sidecar collection.** Identified and measured (22 lost entries in one real test) but not implemented in either collector — touches core copy logic in both, wasn't done opportunistically.
- **`browser-v1.db` collection on Windows.** Identified as the real DuckDuckGo Windows history store but not yet added to either collector's known-browser or Part 2b logic.
- **DuckDuckGo Keychain-key decryption (macOS).** Algorithm and key location are fully known; actually building the extraction (grab the key from Keychain on the live device at collection time, decrypt during extraction) was scoped but not built.
- **DuckDuckGo Windows encryption reverse-engineering.** Confirmed encrypted, but *how* (algorithm, key storage — likely Windows DPAPI or Credential Manager, unconfirmed) was not investigated. Would need to start from binary analysis or live tracing of credential-store access, since the Windows browser source isn't public.
- A Reddit post asking the security/forensics community for help on both open DuckDuckGo questions was drafted (not yet posted as of this chapter) — see chat history if the exact wording is needed again.
