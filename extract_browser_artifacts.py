#!/usr/bin/env python3
"""
extract_browser_artifacts.py
Extracts browsing history AND downloads from collected browser databases
into Excel (.xlsx) files.

Requires: pip install openpyxl

Usage:
    python3 extract_browser_artifacts.py <input_folder> [output_folder]

Output:
    <input_folder>/excel/
        Chrome.xlsx         <- History + Downloads sheets
        Firefox.xlsx        <- History + Downloads sheets
        Safari.xlsx         <- History + Downloads sheets
        all_browsers.xlsx   <- History + Downloads + Execution Log sheets
"""

import sys
import os
import glob
import sqlite3
import shutil
import plistlib
from datetime import datetime, timedelta
from collections import defaultdict

try:
    import openpyxl
    from openpyxl.styles import Font, PatternFill, Alignment
    from openpyxl.utils import get_column_letter
except ImportError:
    print("ERROR: openpyxl is required. Install it with:")
    print("  pip install openpyxl")
    sys.exit(1)


# ---------------------------------------------------------------------------
# Output capture — log() prints to terminal AND stores for the Excel sheet
# ---------------------------------------------------------------------------

_py_log = []  # collects every log() call for the Execution Log sheet


def log(msg=""):
    print(msg)
    _py_log.append(str(msg))


# ---------------------------------------------------------------------------
# Timestamp converters
# ---------------------------------------------------------------------------

_WEBKIT_EPOCH = datetime(1601, 1, 1)
_SAFARI_EPOCH = datetime(2001, 1, 1)


def convert_chromium_ts(ts):
    """WebKit microseconds since 1601-01-01."""
    try:
        if not ts:
            return ""
        return (_WEBKIT_EPOCH + timedelta(microseconds=int(ts))).strftime("%Y-%m-%d %H:%M:%S UTC")
    except Exception:
        return str(ts)


def convert_firefox_ts(ts):
    """Unix microseconds since 1970-01-01."""
    try:
        if not ts:
            return ""
        return datetime.utcfromtimestamp(int(ts) / 1_000_000).strftime("%Y-%m-%d %H:%M:%S UTC")
    except Exception:
        return str(ts)


def convert_safari_ts(ts):
    """Mac absolute seconds since 2001-01-01."""
    try:
        if ts is None:
            return ""
        return (_SAFARI_EPOCH + timedelta(seconds=float(ts))).strftime("%Y-%m-%d %H:%M:%S UTC")
    except Exception:
        return str(ts)


# ---------------------------------------------------------------------------
# Human-readable mappings (Chromium downloads)
# ---------------------------------------------------------------------------

DOWNLOAD_STATE = {
    0: "In Progress",
    1: "Complete",
    2: "Cancelled",
    3: "Interrupted",
    4: "Unknown",
}

DANGER_TYPE = {
    0:  "Safe",
    1:  "Dangerous",
    2:  "Dangerous URL",
    3:  "Dangerous Content",
    4:  "Uncommon",
    5:  "Uncommon",
    6:  "User Validated",
    7:  "Dangerous Host",
    8:  "Potentially Unwanted",
    9:  "Allowlisted",
    10: "Scanning",
    11: "Blocked - Password Protected",
    12: "Blocked - Too Large",
    13: "Blocked - Sensitive",
    14: "Blocked - Unsupported Type",
}


# ---------------------------------------------------------------------------
# History queries
# ---------------------------------------------------------------------------

def query_history_chromium(db_path):
    """Returns list of (visit_time, title, url, visit_count)."""
    rows = []
    tmp = _copy_db(db_path)
    try:
        conn = sqlite3.connect(tmp)
        cur  = conn.cursor()
        cur.execute("""
            SELECT v.visit_time, u.title, u.url, u.visit_count
            FROM visits v
            JOIN urls u ON v.url = u.id
            ORDER BY v.visit_time DESC
        """)
        for ts, title, url, cnt in cur.fetchall():
            rows.append((convert_chromium_ts(ts), title or "", url or "", cnt or 0))
        conn.close()
    except Exception as e:
        rows.append(("ERROR", str(e), "", ""))
    finally:
        _cleanup_tmp(tmp)
    return rows


def query_history_firefox(db_path):
    """Returns list of (visit_time, title, url, visit_count)."""
    rows = []
    tmp = _copy_db(db_path)
    try:
        conn = sqlite3.connect(tmp)
        cur  = conn.cursor()
        cur.execute("""
            SELECT h.visit_date, p.title, p.url, p.visit_count
            FROM moz_historyvisits h
            JOIN moz_places p ON h.place_id = p.id
            ORDER BY h.visit_date DESC
        """)
        for ts, title, url, cnt in cur.fetchall():
            rows.append((convert_firefox_ts(ts), title or "", url or "", cnt or 0))
        conn.close()
    except Exception as e:
        rows.append(("ERROR", str(e), "", ""))
    finally:
        _cleanup_tmp(tmp)
    return rows


def query_history_safari(db_path):
    """Returns list of (visit_time, title, url, visit_count)."""
    rows = []
    tmp = _copy_db(db_path)
    try:
        conn = sqlite3.connect(tmp)
        cur  = conn.cursor()
        cur.execute("""
            SELECT v.visit_time, v.title, i.url, i.visit_count
            FROM history_visits v
            JOIN history_items i ON v.history_item = i.id
            ORDER BY v.visit_time DESC
        """)
        for ts, title, url, cnt in cur.fetchall():
            rows.append((convert_safari_ts(ts), title or "", url or "", cnt or 0))
        conn.close()
    except Exception as e:
        rows.append(("ERROR", str(e), "", ""))
    finally:
        _cleanup_tmp(tmp)
    return rows


# ---------------------------------------------------------------------------
# Downloads queries
# ---------------------------------------------------------------------------

def query_downloads_chromium(db_path):
    """
    Returns list of dicts with full Chromium download metadata.
    Columns: file_name, save_path, download_url, redirect_url,
             start_time, end_time, file_size, state, danger_type,
             mime_type, tab_url, referrer, opened, triggered_by_ext
    """
    rows = []
    tmp = _copy_db(db_path)
    try:
        conn = sqlite3.connect(tmp)
        cur  = conn.cursor()
        cur.execute("""
            SELECT d.target_path, d.start_time, d.end_time, d.total_bytes,
                   d.state, d.danger_type, d.mime_type, d.tab_url, d.referrer,
                   d.opened, d.by_ext_name,
                   GROUP_CONCAT(uc.url, '|||') AS url_chain
            FROM downloads d
            LEFT JOIN downloads_url_chains uc ON d.id = uc.id
            GROUP BY d.id
            ORDER BY d.start_time DESC
        """)
        for (target_path, start_ts, end_ts, total_bytes,
             state, danger_type, mime_type, tab_url, referrer,
             opened, by_ext_name, url_chain) in cur.fetchall():

            save_path  = target_path or ""
            file_name  = os.path.basename(save_path)
            start_time = convert_chromium_ts(start_ts)
            end_time   = convert_chromium_ts(end_ts)

            # Split URL chain: index 0 = original, 1+ = redirects
            urls = [u for u in (url_chain or "").split("|||") if u]
            download_url  = urls[0] if urls else ""
            redirect_url  = " → ".join(urls[1:]) if len(urls) > 1 else ""

            rows.append({
                "file_name":          file_name,
                "save_path":          save_path,
                "download_url":       download_url,
                "redirect_url":       redirect_url,
                "start_time":         start_time,
                "end_time":           end_time,
                "file_size":          total_bytes if total_bytes else "",
                "state":              DOWNLOAD_STATE.get(state, str(state)) if state is not None else "",
                "danger_type":        DANGER_TYPE.get(danger_type, str(danger_type)) if danger_type is not None else "",
                "mime_type":          mime_type or "",
                "tab_url":            tab_url or "",
                "referrer":           referrer or "",
                "opened":             "Yes" if opened else "No",
                "triggered_by_ext":   by_ext_name or "",
            })
        conn.close()
    except Exception as e:
        rows.append({
            "file_name": "ERROR", "save_path": str(e),
            "download_url": "", "redirect_url": "",
            "start_time": "", "end_time": "", "file_size": "",
            "state": "", "danger_type": "", "mime_type": "",
            "tab_url": "", "referrer": "", "opened": "", "triggered_by_ext": "",
        })
    finally:
        _cleanup_tmp(tmp)
    return rows


def query_downloads_firefox(db_path):
    """
    Returns list of dicts. Firefox only provides: download_url, save_path,
    start_time, end_time. Other fields are empty.
    """
    rows = []
    tmp = _copy_db(db_path)
    try:
        conn = sqlite3.connect(tmp)
        cur  = conn.cursor()
        cur.execute("""
            SELECT p.url AS download_url, a.content AS save_path,
                   a.dateAdded AS start_time, a.lastModified AS end_time
            FROM moz_annos a
            JOIN moz_anno_attributes attr ON a.anno_attribute_id = attr.id
            JOIN moz_places p ON a.place_id = p.id
            WHERE attr.name = 'downloads/destinationFileURI'
            ORDER BY a.dateAdded DESC
        """)
        for download_url, save_path, start_ts, end_ts in cur.fetchall():
            # Strip file:/// URI prefix from save path
            clean_path = save_path or ""
            if clean_path.startswith("file:///"):
                clean_path = clean_path[7:]  # keep leading slash on Unix
            elif clean_path.startswith("file://"):
                clean_path = clean_path[7:]

            file_name = os.path.basename(clean_path)

            rows.append({
                "file_name":          file_name,
                "save_path":          clean_path,
                "download_url":       download_url or "",
                "redirect_url":       "",
                "start_time":         convert_firefox_ts(start_ts),
                "end_time":           convert_firefox_ts(end_ts),
                "file_size":          "",
                "state":              "",
                "danger_type":        "",
                "mime_type":          "",
                "tab_url":            "",
                "referrer":           "",
                "opened":             "",
                "triggered_by_ext":   "",
            })
        conn.close()
    except Exception as e:
        rows.append({
            "file_name": "ERROR", "save_path": str(e),
            "download_url": "", "redirect_url": "",
            "start_time": "", "end_time": "", "file_size": "",
            "state": "", "danger_type": "", "mime_type": "",
            "tab_url": "", "referrer": "", "opened": "", "triggered_by_ext": "",
        })
    finally:
        _cleanup_tmp(tmp)
    return rows


def query_downloads_safari(plist_path):
    """
    Returns list of dicts from Safari Downloads.plist.
    Provides: download_url, save_path, start_time, end_time, file_size.
    """
    rows = []
    try:
        with open(plist_path, "rb") as f:
            plist = plistlib.load(f)

        entries = plist.get("DownloadHistory", [])
        for entry in entries:
            url        = entry.get("DownloadEntryURL", "")
            save_path  = entry.get("DownloadEntryPath", "")
            file_name  = os.path.basename(save_path) if save_path else ""
            start_ts   = entry.get("DownloadEntryDateAddedKey")
            end_ts     = entry.get("DownloadEntryDateFinishedKey")
            file_size  = entry.get("DownloadEntryProgressTotalToLoad", "")

            rows.append({
                "file_name":          file_name,
                "save_path":          save_path or "",
                "download_url":       url or "",
                "redirect_url":       "",
                "start_time":         convert_safari_ts(start_ts) if start_ts is not None else "",
                "end_time":           convert_safari_ts(end_ts)   if end_ts   is not None else "",
                "file_size":          int(file_size) if file_size else "",
                "state":              "",
                "danger_type":        "",
                "mime_type":          "",
                "tab_url":            "",
                "referrer":           "",
                "opened":             "",
                "triggered_by_ext":   "",
            })
    except Exception as e:
        rows.append({
            "file_name": "ERROR", "save_path": str(e),
            "download_url": "", "redirect_url": "",
            "start_time": "", "end_time": "", "file_size": "",
            "state": "", "danger_type": "", "mime_type": "",
            "tab_url": "", "referrer": "", "opened": "", "triggered_by_ext": "",
        })
    return rows


# ---------------------------------------------------------------------------
# DB type detection
# ---------------------------------------------------------------------------

def detect_db_type(filename):
    """Returns 'chromium', 'firefox', 'safari', 'safari_downloads', 'unsupported', or None."""
    name = os.path.basename(filename)
    if name == "History":
        return "chromium"
    if name == "places.sqlite":
        return "firefox"
    if name == "History.db":
        return "safari"
    if name == "Downloads.plist":
        return "safari_downloads"
    if name == "Database.sqlite":
        # DuckDuckGo's Core Data history store (see mac_browser.sh /
        # collector/scan_darwin.go). Schema isn't supported here yet — flagged
        # as 'unsupported' so it's surfaced to the analyst instead of silently
        # vanishing (the file itself is still collected untouched either way).
        return "unsupported"
    return None


# ---------------------------------------------------------------------------
# Folder walker
# ---------------------------------------------------------------------------

def walk_folder(input_dir):
    """
    Yields (browser, profile, file_path, db_type) for each recognized file.
    browser = first directory component under input_dir
    profile = parent directory of the file

    Exception: per-app-isolation catches (see mac_browser.sh /
    collector/scan_darwin.go / collector/scan_windows.go / win_browser.ps1)
    are nested one level deeper, since the collectors preserve full
    container/package paths to avoid different apps' same-named subfolders
    colliding:
      - macOS App Sandbox:      Containers/<bundle-id>/<app-internal-path>/<profile>/<file>
      - Windows Store/UWP:      Packages/<PackageFamilyName>/<app-internal-path>/<profile>/<file>
    Using the literal "Containers"/"Packages" folder name as the browser
    would re-introduce that same collision one layer up (in the Excel
    output) — confirmed with real Windows test data where DuckDuckGo,
    Microsoft.MicrosoftOfficeHub, MicrosoftWindows.Client.CBS, and
    MicrosoftWindows.Client.WebExperience all collapsed into one generic
    "Packages" browser before this fix — so the bundle id / package family
    name is used as the browser identity instead.
    """
    GROUPED_PREFIXES = ("Containers", "Packages")

    input_dir = os.path.abspath(input_dir)
    for dirpath, dirnames, filenames in os.walk(input_dir):
        # Skip the excel output folder
        dirnames[:] = [d for d in dirnames if d != "excel"]

        rel = os.path.relpath(dirpath, input_dir)
        parts = rel.split(os.sep) if rel != "." else []

        if not parts:
            continue

        if parts[0] in GROUPED_PREFIXES and len(parts) > 1:
            browser = parts[1]
            profile = parts[-1] if len(parts) > 2 else parts[1]
        else:
            browser = parts[0]
            profile = parts[-1] if len(parts) > 1 else parts[0]

        for fname in filenames:
            db_type = detect_db_type(fname)
            if db_type is None:
                continue
            yield browser, profile, os.path.join(dirpath, fname), db_type


# ---------------------------------------------------------------------------
# SQLite copy helpers (avoids locking issues)
# ---------------------------------------------------------------------------

def _copy_db(db_path):
    """Copy DB to a temp location so we can open it read-only without locks."""
    tmp = db_path + ".extract_tmp"
    shutil.copy2(db_path, tmp)
    return tmp


def _cleanup_tmp(tmp_path):
    try:
        if tmp_path and os.path.exists(tmp_path):
            os.remove(tmp_path)
    except Exception:
        pass


# ---------------------------------------------------------------------------
# Cell sanitizer — strips characters Excel cannot handle in XML 1.0
# (non-BMP Unicode: emoji and other codepoints above U+FFFF)
# ---------------------------------------------------------------------------

def _sanitize(val):
    """
    Replace non-BMP Unicode characters (emoji, U+10000 and above) with their
    Unicode codepoint notation, e.g. 🔥 → [U+1F525].

    WHY: Excel's XML 1.0 parser cannot handle raw UTF-8 4-byte sequences for
    supplementary characters, causing a 'We found a problem' repair dialog.

    WHY NOT SILENT DROP: Silently removing characters would tamper with the
    artefact data. Replacing with [U+XXXX] notation preserves the information
    (the analyst sees exactly which characters were present) without corrupting
    the output file.

    SCOPE: Only affects page TITLES in Brave/Default (YouTube/social media titles
    with decorative emoji). URLs are never affected — emoji in URLs are already
    percent-encoded by the browser (e.g. %F0%9F%94%A5).

    SOURCE DATA INTEGRITY: This function is only called when writing to Excel.
    The original SQLite .db files in the collection zip are NEVER modified.
    """
    if val is None:
        return None
    s = str(val)
    result = []
    for ch in s:
        if ord(ch) > 0xFFFF:
            result.append(f"[U+{ord(ch):04X}]")
        else:
            result.append(ch)
    cleaned = "".join(result)
    return cleaned if cleaned else None


# ---------------------------------------------------------------------------
# Excel helpers — data sheets
# ---------------------------------------------------------------------------

# NOTE: openpyxl 3.x prepends "00" (transparent alpha) to 6-char hex colours.
# All colours MUST use the full 8-char ARGB format ("FF" prefix = fully opaque).
_HEADER_FILL  = PatternFill("solid", fgColor="FF1F4E79")
_HEADER_FONT  = Font(color="FFFFFFFF", bold=True)
_HEADER_ALIGN = Alignment(horizontal="center", vertical="center", wrap_text=False)


def _write_sheet(ws, headers, rows):
    """Write a header row + data rows into a worksheet with basic formatting."""
    ws.append(headers)
    header_row = ws[1]
    for cell in header_row:
        cell.font      = _HEADER_FONT
        cell.fill      = _HEADER_FILL
        cell.alignment = _HEADER_ALIGN

    for row in rows:
        ws.append([_sanitize(v) for v in row])

    # Auto-width (capped at 80)
    for col_idx, _ in enumerate(headers, 1):
        col_letter = get_column_letter(col_idx)
        max_len = len(str(headers[col_idx - 1]))
        for row in ws.iter_rows(min_row=2, min_col=col_idx, max_col=col_idx):
            for cell in row:
                try:
                    cell_len = len(str(cell.value)) if cell.value is not None else 0
                    if cell_len > max_len:
                        max_len = cell_len
                except Exception:
                    pass
        ws.column_dimensions[col_letter].width = min(max_len + 2, 80)

    ws.freeze_panes = "A2"


HISTORY_HEADERS_BROWSER  = ["Profile", "Visit Time", "Title", "URL", "Visit Count"]
HISTORY_HEADERS_COMBINED = ["Browser", "Profile", "Visit Time", "Title", "URL", "Visit Count"]

DOWNLOAD_HEADERS_BROWSER  = [
    "Profile", "File Name", "Save Path", "Download URL", "Redirect URL",
    "Start Time", "End Time", "File Size (bytes)", "State", "Danger Type",
    "MIME Type", "Tab URL", "Referrer", "Opened", "Triggered By Extension",
]
DOWNLOAD_HEADERS_COMBINED = [
    "Browser", "Profile", "File Name", "Save Path", "Download URL", "Redirect URL",
    "Start Time", "End Time", "File Size (bytes)", "State", "Danger Type",
    "MIME Type", "Tab URL", "Referrer", "Opened", "Triggered By Extension",
]


def _history_row_browser(profile, r):
    return [profile, r[0], r[1], r[2], r[3]]


def _history_row_combined(browser, profile, r):
    return [browser, profile, r[0], r[1], r[2], r[3]]


def _download_row_browser(profile, d):
    return [
        profile,
        d["file_name"], d["save_path"], d["download_url"], d["redirect_url"],
        d["start_time"], d["end_time"], d["file_size"],
        d["state"], d["danger_type"], d["mime_type"],
        d["tab_url"], d["referrer"], d["opened"], d["triggered_by_ext"],
    ]


def _download_row_combined(browser, profile, d):
    return [
        browser, profile,
        d["file_name"], d["save_path"], d["download_url"], d["redirect_url"],
        d["start_time"], d["end_time"], d["file_size"],
        d["state"], d["danger_type"], d["mime_type"],
        d["tab_url"], d["referrer"], d["opened"], d["triggered_by_ext"],
    ]


# ---------------------------------------------------------------------------
# Excel helpers — Execution Log sheet
# ---------------------------------------------------------------------------

# Fill colours for log line classification
# All colours use 8-char ARGB ("FF" prefix) — openpyxl 3.x requires this.
_FILL_SECTION = PatternFill("solid", fgColor="FF1F4E79")   # dark blue  — section headers
_FILL_GREEN   = PatternFill("solid", fgColor="FFC6EFCE")   # light green — success lines
_FILL_RED     = PatternFill("solid", fgColor="FFFFC7CE")   # light red   — errors / attention
_FILL_ORANGE  = PatternFill("solid", fgColor="FFFFEB9C")   # light amber — not found / empty
_FILL_GREY    = PatternFill("solid", fgColor="FFD9D9D9")   # grey        — separator lines (===)

_FONT_SECTION = Font(color="FFFFFFFF", bold=True, size=11)
_FONT_BOLD    = Font(bold=True)


def _classify_fill(line):
    """Return a fill colour based on the content of a log line, or None."""
    s = line.strip()
    if s.startswith("===") or s.startswith("---"):
        return _FILL_GREY
    if (s.startswith("[COLLECTED]") or s.startswith("[OK]")
            or s.startswith("[SAVED]") or s.startswith("[✓]")):
        return _FILL_GREEN
    if s.startswith("[ERROR]") or "ATTENTION" in s:
        return _FILL_RED
    if s.startswith("[NOT FOUND]") or s.startswith("[EMPTY]") or s.startswith("[SKIPPED]"):
        return _FILL_ORANGE
    return None


def _append_section_header(ws, title):
    """Add a full-width dark-blue section header row."""
    ws.append([title])
    row_idx = ws.max_row
    cell = ws.cell(row=row_idx, column=1)
    cell.font      = _FONT_SECTION
    cell.fill      = _FILL_SECTION
    cell.alignment = Alignment(horizontal="left", vertical="center")


def _append_log_line(ws, line):
    """Add a single log line, optionally colour-coded.

    openpyxl treats any string starting with '=' as a formula and writes it
    as <f>...</f> in the XML.  Separator lines like '=========' start with '='
    and would be stored as invalid formula cells, causing Excel's repair dialog.
    Fix: after append, force data_type back to string ('s') for those cells.
    """
    safe = _sanitize(line)
    ws.append([safe])
    cell = ws.cell(row=ws.max_row, column=1)
    # Force string type — prevents '==...' lines being stored as formula cells
    if cell.data_type == "f":
        cell.data_type = "s"
    fill = _classify_fill(line)
    if fill:
        cell.fill = fill


def _write_execution_log_sheet(wb, input_dir, script_log_lines, python_log_lines):
    """
    Add 'Execution Log' sheet to wb containing:
      Section 1 — Collection Script Log  (Script-execution-results-*.txt)
      Section 2 — Extraction Script Output  (captured Python console output)
    """
    ws = wb.create_sheet("Execution Log")
    ws.column_dimensions["A"].width = 130

    # ---- Section 1: collection script txt ----
    # Find the file name to use in the header
    matches = glob.glob(os.path.join(input_dir, "Script-execution-results-*.txt"))
    txt_label = os.path.basename(matches[0]) if matches else "Script-execution-results-*.txt"
    _append_section_header(ws, f"  COLLECTION SCRIPT LOG  —  {txt_label}")

    if script_log_lines:
        for line in script_log_lines:
            _append_log_line(ws, line)
    else:
        ws.append(["  (Script-execution-results-*.txt not found in input folder)"])

    # Empty separator
    ws.append([""])

    # ---- Section 2: Python extraction output ----
    _append_section_header(ws, "  EXTRACTION SCRIPT OUTPUT")
    for line in python_log_lines:
        _append_log_line(ws, line)


# ---------------------------------------------------------------------------
# Read collection script log from input folder
# ---------------------------------------------------------------------------

def _read_collection_log(input_dir):
    """Find and read Script-execution-results-*.txt; return list of lines."""
    matches = glob.glob(os.path.join(input_dir, "Script-execution-results-*.txt"))
    if not matches:
        return []
    with open(matches[0], "r", encoding="utf-8", errors="replace") as f:
        return [line.rstrip("\n") for line in f.readlines()]


# ---------------------------------------------------------------------------
# Main extraction logic
# ---------------------------------------------------------------------------

def main():
    if len(sys.argv) < 2:
        print("Usage: python3 extract_browser_artifacts.py <input_folder> [output_folder]")
        sys.exit(1)

    input_dir  = sys.argv[1]
    output_dir = sys.argv[2] if len(sys.argv) > 2 else os.path.join(input_dir, "excel")

    if not os.path.isdir(input_dir):
        print(f"ERROR: Input folder not found: {input_dir}")
        sys.exit(1)

    os.makedirs(output_dir, exist_ok=True)

    # Read collection script log upfront (before we start adding our own output)
    script_log_lines = _read_collection_log(input_dir)

    # Collect data: per-browser history and downloads
    # Structure: {browser: {profile: {"history": [...], "downloads": [...]}}}
    browser_data = defaultdict(lambda: defaultdict(lambda: {"history": [], "downloads": []}))

    errors    = []
    skipped   = []
    collected = 0

    for browser, profile, file_path, db_type in walk_folder(input_dir):
        if db_type == "unsupported":
            skipped.append((browser, profile, file_path))
            log(f"  [SKIPPED] {browser} / {profile} — {os.path.basename(file_path)} "
                f"(collected but schema not supported yet — needs manual review)")
            continue
        try:
            if db_type == "chromium":
                hist  = query_history_chromium(file_path)
                downs = query_downloads_chromium(file_path)
            elif db_type == "firefox":
                hist  = query_history_firefox(file_path)
                downs = query_downloads_firefox(file_path)
            elif db_type == "safari":
                hist  = query_history_safari(file_path)
                downs = []   # Safari history DB has no downloads table
            elif db_type == "safari_downloads":
                hist  = []   # Downloads.plist has no history
                downs = query_downloads_safari(file_path)
            else:
                continue

            # Check for query-level errors
            if hist and hist[0][0] == "ERROR":
                errors.append((file_path, hist[0][1]))
                hist = []
            if downs and downs[0].get("file_name") == "ERROR":
                errors.append((file_path, downs[0]["save_path"]))
                downs = []

            browser_data[browser][profile]["history"].extend(hist)
            browser_data[browser][profile]["downloads"].extend(downs)

            if hist or downs:
                collected += 1
                label = db_type.replace("_", " ").title()
                log(f"  [OK] {browser} / {profile} — {label} "
                    f"({len(hist)} history, {len(downs)} downloads)")

        except Exception as e:
            errors.append((file_path, str(e)))
            log(f"  [ERROR] {file_path}")
            log(f"          {e}")
            log(f"          To inspect manually: sqlite3 \"{file_path}\"")

    if not browser_data and not errors and not skipped:
        log("\nNo browser database files found in the input folder.")
        sys.exit(0)

    # --- Write per-browser Excel files ---
    all_history_combined   = []
    all_downloads_combined = []

    for browser in sorted(browser_data.keys()):
        wb = openpyxl.Workbook()

        # History sheet
        ws_hist = wb.active
        ws_hist.title = "History"
        history_rows = []
        for profile in sorted(browser_data[browser].keys()):
            for r in browser_data[browser][profile]["history"]:
                history_rows.append(_history_row_browser(profile, r))
                all_history_combined.append(_history_row_combined(browser, profile, r))
        _write_sheet(ws_hist, HISTORY_HEADERS_BROWSER, history_rows)

        # Downloads sheet
        ws_down = wb.create_sheet("Downloads")
        download_rows = []
        for profile in sorted(browser_data[browser].keys()):
            for d in browser_data[browser][profile]["downloads"]:
                download_rows.append(_download_row_browser(profile, d))
                all_downloads_combined.append(_download_row_combined(browser, profile, d))
        _write_sheet(ws_down, DOWNLOAD_HEADERS_BROWSER, download_rows)

        out_path = os.path.join(output_dir, f"{browser}.xlsx")
        wb.save(out_path)
        log(f"  [SAVED] {out_path}  ({len(history_rows)} history rows, {len(download_rows)} download rows)")

    # --- Write combined all_browsers.xlsx ---
    wb_all = openpyxl.Workbook()

    ws_all_hist = wb_all.active
    ws_all_hist.title = "History"
    _write_sheet(ws_all_hist, HISTORY_HEADERS_COMBINED, all_history_combined)

    ws_all_down = wb_all.create_sheet("Downloads")
    _write_sheet(ws_all_down, DOWNLOAD_HEADERS_COMBINED, all_downloads_combined)

    # --- Summary lines (captured into _py_log before writing the sheet) ---
    log()
    log("=" * 50)
    if errors:
        log(f"ATTENTION — {len(errors)} file(s) could not be extracted:")
        for path, reason in errors:
            log(f"  {path}")
            log(f"    Reason : {reason}")
            log(f"    Inspect: sqlite3 \"{path}\"")
    else:
        log("[✓] All supported files extracted successfully.")
    if skipped:
        log(f"NOTE — {len(skipped)} file(s) collected but not extracted (unsupported format, needs manual review):")
        for browser, profile, path in skipped:
            log(f"  {browser} / {profile} — {path}")
            log(f"    Inspect manually: sqlite3 \"{path}\"")
    log(f"Output folder: {output_dir}")
    log("=" * 50)

    # --- Add Execution Log sheet and save all_browsers.xlsx ---
    _write_execution_log_sheet(wb_all, input_dir, script_log_lines, _py_log)

    all_path = os.path.join(output_dir, "all_browsers.xlsx")
    wb_all.save(all_path)
    print(f"  [SAVED] {all_path}  ({len(all_history_combined)} history rows, "
          f"{len(all_downloads_combined)} download rows + Execution Log sheet)")


if __name__ == "__main__":
    main()
