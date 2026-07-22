#Requires -Version 5.1
$ErrorActionPreference = 'SilentlyContinue'

# --- Helper Functions ---

function Get-ConsoleUser {
    # Method 1: WMI ComputerSystem
    try {
        $u = (Get-CimInstance Win32_ComputerSystem -ErrorAction Stop).UserName
        if ($u -and $u -ne '') { return $u.Split('\')[-1] }
    } catch {}

    # Method 2: quser
    try {
        $q = & quser 2>$null
        $line = $q | Where-Object { $_ -match 'Active' } | Select-Object -First 1
        if ($line -match '^\s*>?\s*(\S+)') { return $Matches[1].TrimStart('>') }
    } catch {}

    # Method 3: Explorer process owner
    try {
        $proc  = Get-CimInstance Win32_Process -Filter "Name='explorer.exe'" | Select-Object -First 1
        $owner = $proc | Invoke-CimMethod -MethodName GetOwner
        if ($owner.User) { return $owner.User }
    } catch {}

    throw "Could not determine logged-in console user."
}

function Get-7ZipPath {
    $candidates = @(
        "$env:ProgramFiles\7-Zip\7z.exe",
        "${env:ProgramFiles(x86)}\7-Zip\7z.exe",
        "C:\Program Files\7-Zip\7z.exe",
        "C:\Program Files (x86)\7-Zip\7z.exe"
    )
    foreach ($p in $candidates) {
        if (Test-Path $p) { return $p }
    }
    $inPath = Get-Command 7z -ErrorAction SilentlyContinue
    if ($inPath) { return $inPath.Source }
    return $null
}

function Test-IsSQLite {
    param([string]$FilePath)
    try {
        $header = New-Object byte[] 16
        $fs     = [System.IO.File]::OpenRead($FilePath)
        $read   = $fs.Read($header, 0, 16)
        $fs.Close()
        if ($read -lt 16) { return $false }
        $magic = [System.Text.Encoding]::ASCII.GetString($header)
        return $magic -eq "SQLite format 3`0"
    } catch {
        return $false
    }
}

# --- Initialization ---

$HostName  = $env:COMPUTERNAME
$Timestamp = [int](New-TimeSpan -Start ([datetime]"1970-01-01T00:00:00Z").ToUniversalTime() `
                                -End   (Get-Date).ToUniversalTime()).TotalSeconds
$OutputDir = "C:\Windows\Temp\${HostName}_${Timestamp}"
$ZipFile   = "C:\Windows\Temp\${HostName}_${Timestamp}.zip"
New-Item -ItemType Directory -Path $OutputDir -Force | Out-Null

$CurrentUser      = Get-ConsoleUser
$UserProfile      = "C:\Users\$CurrentUser"
$UserLocalAppData = "$UserProfile\AppData\Local"
$UserAppData      = "$UserProfile\AppData\Roaming"

# --- Initialize Log File ---

$LogFile = "$OutputDir\Script-execution-results-${Timestamp}.txt"
$WinVer  = [System.Environment]::OSVersion.Version.ToString()

@"
==========================================
  Browser Forensics Collection Log
==========================================
Collection Timestamp : $((Get-Date).ToUniversalTime().ToString('yyyy-MM-dd HH:mm:ss UTC'))
Unix Timestamp       : $Timestamp
Hostname             : $HostName
Logged-in User       : $CurrentUser
Windows Version      : $WinVer
Output Zip           : $ZipFile

==========================================
  Part 1: Known Browsers
==========================================
"@ | Set-Content -Path $LogFile -Encoding UTF8

# --- Part 1: Known Browsers ---

$KnownBrowsers = @(
    @{ Name="Chrome";        Base="$UserLocalAppData\Google\Chrome\User Data";               Files=@("History") }
    @{ Name="Chromium";      Base="$UserLocalAppData\Chromium\User Data";                    Files=@("History") }
    @{ Name="Edge";          Base="$UserLocalAppData\Microsoft\Edge\User Data";              Files=@("History") }
    @{ Name="Brave";         Base="$UserLocalAppData\BraveSoftware\Brave-Browser\User Data"; Files=@("History") }
    @{ Name="Opera";         Base="$UserLocalAppData\Opera Software\Opera Stable";           Files=@("History") }
    @{ Name="Opera";         Base="$UserAppData\Opera Software\Opera Stable";                Files=@("History") }
    @{ Name="Vivaldi";       Base="$UserLocalAppData\Vivaldi\User Data";                     Files=@("History") }
    @{ Name="Firefox";       Base="$UserAppData\Mozilla\Firefox\Profiles";                   Files=@("places.sqlite") }
)

$KnownBasePaths = $KnownBrowsers | ForEach-Object { $_.Base }

foreach ($browser in $KnownBrowsers) {
    if (-not (Test-Path $browser.Base)) {
        Add-Content -Path $LogFile -Value "[NOT FOUND]  $($browser.Name) | Path: $($browser.Base)"
        continue
    }
    foreach ($fileName in $browser.Files) {
        $found = Get-ChildItem -Path $browser.Base -Recurse -Filter $fileName -ErrorAction SilentlyContinue
        if (-not $found) {
            Add-Content -Path $LogFile -Value "[EMPTY]      $($browser.Name) | No $fileName found in $($browser.Base)"
            continue
        }
        foreach ($f in $found) {
            $ProfileName = $f.Directory.Name
            $destPath    = Join-Path $OutputDir "$($browser.Name)\$ProfileName"
            New-Item -ItemType Directory -Path $destPath -Force | Out-Null
            $destFile = Join-Path $destPath $f.Name
            try {
                Copy-Item -Path $f.FullName -Destination $destFile -Force -ErrorAction Stop
                $size = "{0:N0} bytes" -f $f.Length
                Add-Content -Path $LogFile -Value "[COLLECTED]  $($browser.Name) | Profile: $ProfileName | $($f.FullName) | Size: $size"
            } catch {
                Add-Content -Path $LogFile -Value "[ERROR]      $($browser.Name) | Profile: $ProfileName | $($f.FullName) | Copy failed"
            }
        }
    }
}

# --- Part 2: Unknown / New Browsers ---

Add-Content -Path $LogFile -Value ""
Add-Content -Path $LogFile -Value "=========================================="
Add-Content -Path $LogFile -Value "  Part 2: Unknown / New Browsers"
Add-Content -Path $LogFile -Value "=========================================="

$ScanRoots   = @($UserLocalAppData, $UserAppData)
$TargetFiles = @("History", "places.sqlite", "History.db")
$PackagesDir = "$UserLocalAppData\Packages"

foreach ($root in $ScanRoots) {
    if (-not (Test-Path $root)) { continue }
    foreach ($targetName in $TargetFiles) {
        $candidates = Get-ChildItem -Path $root -Recurse -Depth 5 -Filter $targetName -ErrorAction SilentlyContinue
        foreach ($f in $candidates) {
            # Skip the Packages subtree here — it's scanned separately below as
            # Part 2b, one root per package, so each Store/UWP app keeps its own
            # identity instead of collapsing into a generic "Packages" bucket.
            if ($f.FullName.StartsWith($PackagesDir, [System.StringComparison]::OrdinalIgnoreCase)) { continue }

            # Skip known browsers already captured in Part 1
            $isKnown = $false
            foreach ($knownBase in $KnownBasePaths) {
                if ($f.FullName.StartsWith($knownBase, [System.StringComparison]::OrdinalIgnoreCase)) {
                    $isKnown = $true; break
                }
            }
            if ($isKnown) { continue }

            # Verify it is actually a SQLite database
            if (-not (Test-IsSQLite $f.FullName)) { continue }

            # Preserve full relative directory path from scan root (e.g. Zoho\Ulaa\Default)
            $relative = $f.FullName.Substring($root.Length).TrimStart('\')
            $relDir   = Split-Path $relative -Parent

            $destPath = Join-Path $OutputDir $relDir
            New-Item -ItemType Directory -Path $destPath -Force | Out-Null
            $destFile    = Join-Path $destPath $f.Name
            $browserName = $relative.Split('\')[0]
            try {
                Copy-Item -Path $f.FullName -Destination $destFile -Force -ErrorAction Stop
                $size = "{0:N0} bytes" -f $f.Length
                Add-Content -Path $LogFile -Value "[COLLECTED]  $browserName (Unknown) | $($f.FullName) | Size: $size"
            } catch {
                Add-Content -Path $LogFile -Value "[ERROR]      $($f.FullName) | Copy failed"
            }
        }
    }
}

# --- Part 2b: unknown packaged (Store/UWP) browsers under AppData\Local\Packages ---
# Windows Store/UWP apps run in their own isolated "package" folder under
# AppData\Local\Packages\<PackageFamilyName>\..., the Windows equivalent of
# macOS App Sandbox Containers. Real example that motivated this: DuckDuckGo's
# Windows build is a Store app whose history lives at
# Packages\DuckDuckGo.DesktopBrowser_<id>\LocalState\DDGWebView\Default\History
# — a standard Chromium-schema History file, fully collectible, but without
# per-package handling every packaged app's match got merged into one generic
# "Packages (Unknown)" bucket. Confirmed with real test data: DuckDuckGo,
# Microsoft.MicrosoftOfficeHub, MicrosoftWindows.Client.CBS, and
# MicrosoftWindows.Client.WebExperience (each embedding Edge WebView2) all
# collapsed into that one bucket before this fix. Each package is scanned as
# its own root so matches nest under Packages\<PackageFamilyName>\... in the
# output, exactly mirroring mac_browser.sh's Part 2b for Containers.
Add-Content -Path $LogFile -Value ""
Add-Content -Path $LogFile -Value "=========================================="
Add-Content -Path $LogFile -Value "  Part 2b: Unknown Packaged (Store/UWP) Browsers"
Add-Content -Path $LogFile -Value "=========================================="

if (Test-Path $PackagesDir) {
    Get-ChildItem -Path $PackagesDir -Directory -ErrorAction SilentlyContinue | ForEach-Object {
        $PackageFamilyName = $_.Name
        $PackageRoot        = $_.FullName
        foreach ($targetName in $TargetFiles) {
            $candidates = Get-ChildItem -Path $PackageRoot -Recurse -Depth 5 -Filter $targetName -ErrorAction SilentlyContinue
            foreach ($f in $candidates) {
                if (-not (Test-IsSQLite $f.FullName)) { continue }

                $relative = $f.FullName.Substring($PackageRoot.Length).TrimStart('\')
                $relDir   = Split-Path $relative -Parent
                $destPath = Join-Path $OutputDir "Packages\$PackageFamilyName\$relDir"
                New-Item -ItemType Directory -Path $destPath -Force | Out-Null
                $destFile = Join-Path $destPath $f.Name
                try {
                    Copy-Item -Path $f.FullName -Destination $destFile -Force -ErrorAction Stop
                    $size = "{0:N0} bytes" -f $f.Length
                    Add-Content -Path $LogFile -Value "[COLLECTED]  $PackageFamilyName (Unknown, Packaged) | $($f.FullName) | Size: $size"
                } catch {
                    Add-Content -Path $LogFile -Value "[ERROR]      $($f.FullName) | Copy failed"
                }
            }
        }
    }
}

# --- Collection Summary ---

$Collected = (Select-String -Path $LogFile -Pattern '^\[COLLECTED\]' -ErrorAction SilentlyContinue).Count
$Errors    = (Select-String -Path $LogFile -Pattern '^\[ERROR\]'     -ErrorAction SilentlyContinue).Count
$NotFound  = (Select-String -Path $LogFile -Pattern '^\[NOT FOUND\]' -ErrorAction SilentlyContinue).Count

Add-Content -Path $LogFile -Value ""
Add-Content -Path $LogFile -Value "=========================================="
Add-Content -Path $LogFile -Value "  Collection Summary"
Add-Content -Path $LogFile -Value "=========================================="
Add-Content -Path $LogFile -Value "Files Collected : $Collected"
Add-Content -Path $LogFile -Value "Errors          : $Errors"
Add-Content -Path $LogFile -Value "Not Found       : $NotFound"
Add-Content -Path $LogFile -Value "Completed At    : $((Get-Date).ToUniversalTime().ToString('yyyy-MM-dd HH:mm:ss UTC'))"

# --- Zip and Cleanup ---

$SevenZip = Get-7ZipPath

if ($SevenZip) {
    & $SevenZip a -tzip -p"infected" -mhe=on "$ZipFile" "$OutputDir" | Out-Null
} else {
    Compress-Archive -Path $OutputDir -DestinationPath $ZipFile -Force
    Write-Host "WARNING: 7-Zip not found. Archive is NOT password-protected."
}

Remove-Item -Path $OutputDir -Recurse -Force -ErrorAction SilentlyContinue
if (Test-Path $OutputDir) {
    & cmd /c rmdir /s /q "$OutputDir"
}

# --- Output ---

Write-Host ""
Write-Host "=== Collection Complete ==="
Write-Host "File : $ZipFile"
Write-Host ""
Write-Host "Once zip is copied, delete it with:"
Write-Host "  Remove-Item -Path `"$ZipFile`" -Force"
