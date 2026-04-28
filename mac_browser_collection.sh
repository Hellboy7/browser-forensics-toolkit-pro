#!/bin/bash

# Create output folder: /tmp/<hostname>_<timestamp>
HOSTNAME=$(hostname)
TIMESTAMP=$(date +"%s")
OUTPUT_DIR="/tmp/${HOSTNAME}_${TIMESTAMP}"
ZIP_FILE="/tmp/${HOSTNAME}_${TIMESTAMP}.zip"
mkdir -p "$OUTPUT_DIR"

# Detect the actual logged-in user (handles RTR/root execution)
CURRENT_USER=$(stat -f "%Su" /dev/console)
USER_HOME="/Users/$CURRENT_USER"

# Initialize log file
LOG_FILE="$OUTPUT_DIR/Script-execution-results-${TIMESTAMP}.txt"
{
    echo "=========================================="
    echo "  Browser Forensics Collection Log"
    echo "=========================================="
    echo "Collection Timestamp : $(date -u '+%Y-%m-%d %H:%M:%S UTC')"
    echo "Unix Timestamp       : $TIMESTAMP"
    echo "Hostname             : $HOSTNAME"
    echo "Logged-in User       : $CURRENT_USER"
    echo "macOS Version        : $(sw_vers -productVersion 2>/dev/null || echo 'Unknown')"
    echo "Output Zip           : $ZIP_FILE"
    echo ""
    echo "=========================================="
    echo "  Part 1: Known Browsers"
    echo "=========================================="
} > "$LOG_FILE"

# Only search known browser locations for History DBs
BROWSERS=(
    "Chrome:$USER_HOME/Library/Application Support/Google/Chrome"
    "Chromium:$USER_HOME/Library/Application Support/Chromium"
    "Edge:$USER_HOME/Library/Application Support/Microsoft Edge"
    "Brave:$USER_HOME/Library/Application Support/BraveSoftware/Brave-Browser"
    "Opera:$USER_HOME/Library/Application Support/com.operasoftware.Opera"
    "Vivaldi:$USER_HOME/Library/Application Support/Vivaldi"
    "Arc:$USER_HOME/Library/Application Support/Arc"
    "Firefox:$USER_HOME/Library/Application Support/Firefox/Profiles"
    "Safari:$USER_HOME/Library/Safari"
)

for entry in "${BROWSERS[@]}"; do
    name="${entry%%:*}"
    path="${entry#*:}"

    if [ ! -d "$path" ]; then
        echo "[NOT FOUND]  $name | Path: $path" >> "$LOG_FILE"
        continue
    fi

    files=$(find "$path" \( -name "History" -o -name "places.sqlite" -o -name "History.db" \) 2>/dev/null)

    if [ -n "$files" ]; then
        DEST="$OUTPUT_DIR/$name"
        mkdir -p "$DEST"
        echo "$files" | while read -r f; do
            PROFILE=$(basename "$(dirname "$f")")
            mkdir -p "$DEST/$PROFILE"
            if cp "$f" "$DEST/$PROFILE/" 2>/dev/null; then
                SIZE=$(du -sh "$f" 2>/dev/null | cut -f1)
                echo "[COLLECTED]  $name | Profile: $PROFILE | $f | Size: $SIZE" >> "$LOG_FILE"
            else
                echo "[ERROR]      $name | Profile: $PROFILE | $f | Copy failed" >> "$LOG_FILE"
            fi
        done
    else
        echo "[EMPTY]      $name | No history files found in $path" >> "$LOG_FILE"
    fi
done

# Safari Downloads.plist (separate from History.db)
SAFARI_DOWNLOADS="$USER_HOME/Library/Safari/Downloads.plist"
mkdir -p "$OUTPUT_DIR/Safari"
if [ -f "$SAFARI_DOWNLOADS" ]; then
    if cp "$SAFARI_DOWNLOADS" "$OUTPUT_DIR/Safari/" 2>/dev/null; then
        SIZE=$(du -sh "$SAFARI_DOWNLOADS" 2>/dev/null | cut -f1)
        echo "[COLLECTED]  Safari | Downloads.plist | $SAFARI_DOWNLOADS | Size: $SIZE" >> "$LOG_FILE"
    else
        echo "[ERROR]      Safari | Downloads.plist | $SAFARI_DOWNLOADS | Copy failed" >> "$LOG_FILE"
    fi
else
    echo "[NOT FOUND]  Safari | Downloads.plist | $SAFARI_DOWNLOADS" >> "$LOG_FILE"
fi

# --- Part 2: Unknown/new browsers in Application Support ---
echo "" >> "$LOG_FILE"
echo "==========================================" >> "$LOG_FILE"
echo "  Part 2: Unknown / New Browsers" >> "$LOG_FILE"
echo "==========================================" >> "$LOG_FILE"

KNOWN_PATHS=(
    "Google/Chrome/"
    "Chromium/"
    "Microsoft Edge/"
    "BraveSoftware/"
    "com.operasoftware.Opera/"
    "Vivaldi/"
    "Arc/"
    "Firefox/"
)

EXCLUDE=$(IFS='|'; echo "${KNOWN_PATHS[*]}")

find "$USER_HOME/Library/Application Support" \
    -maxdepth 4 \
    \( -name "History" -o -name "places.sqlite" -o -name "History.db" \) \
    2>/dev/null \
    | grep -vE "($EXCLUDE)" \
    | while read -r f; do
        if file "$f" 2>/dev/null | grep -qi "sqlite"; then
            REL_DIR=$(dirname "$f" | sed "s|$USER_HOME/Library/Application Support/||")
            BROWSER_NAME=$(echo "$REL_DIR" | cut -d'/' -f1)
            mkdir -p "$OUTPUT_DIR/$REL_DIR"
            if cp "$f" "$OUTPUT_DIR/$REL_DIR/" 2>/dev/null; then
                SIZE=$(du -sh "$f" 2>/dev/null | cut -f1)
                echo "[COLLECTED]  $BROWSER_NAME (Unknown) | $f | Size: $SIZE" >> "$LOG_FILE"
            else
                echo "[ERROR]      $f | Copy failed" >> "$LOG_FILE"
            fi
        fi
    done

# --- Collection Summary ---
echo "" >> "$LOG_FILE"
echo "==========================================" >> "$LOG_FILE"
echo "  Collection Summary" >> "$LOG_FILE"
echo "==========================================" >> "$LOG_FILE"
COLLECTED=$(grep -c "^\[COLLECTED\]" "$LOG_FILE" 2>/dev/null)
ERRORS=$(grep -c "^\[ERROR\]" "$LOG_FILE" 2>/dev/null)
NOT_FOUND=$(grep -c "^\[NOT FOUND\]" "$LOG_FILE" 2>/dev/null)
echo "Files Collected : $COLLECTED" >> "$LOG_FILE"
echo "Errors          : $ERRORS" >> "$LOG_FILE"
echo "Not Found       : $NOT_FOUND" >> "$LOG_FILE"
echo "Completed At    : $(date -u '+%Y-%m-%d %H:%M:%S UTC')" >> "$LOG_FILE"

# Zip with password, delete original folder
FOLDER_NAME="${HOSTNAME}_${TIMESTAMP}"
(cd /tmp && zip -r -P "infected" "$ZIP_FILE" "$FOLDER_NAME") > /dev/null 2>&1
rm -rf "$OUTPUT_DIR"

echo ""
echo "=== Collection Complete ==="
echo "File : $ZIP_FILE"
echo ""
echo "Once zip is copied, delete it with:"
echo "  rm -f \"$ZIP_FILE\""
