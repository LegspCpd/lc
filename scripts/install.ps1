[CmdletBinding()]
param(
    [string]$Version = "latest",
    [ValidateSet("amd64", "arm64", "386")]
    [string]$Arch = "",
    [string]$InstallDir = "",
    [string]$Repo = "LegspCpd/lc",
    [switch]$AddToPath
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    $InstallDir = Join-Path $env:LOCALAPPDATA "lc\bin"
}

if ([string]::IsNullOrWhiteSpace($Arch)) {
    $osArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
    switch ($osArch) {
        "X64"   { $Arch = "amd64" }
        "Arm64" { $Arch = "arm64" }
        "X86"   { $Arch = "386" }
        default { throw "Unsupported Windows architecture '$osArch'. Pass -Arch amd64, arm64, or 386." }
    }
}

if ($Version -ne "latest" -and -not $Version.StartsWith("v")) {
    $Version = "v$Version"
}
if ($Version -eq "latest") {
    $base = "https://github.com/$Repo/releases/latest/download"
} else {
    $base = "https://github.com/$Repo/releases/download/$Version"
}

$archive = "lc-windows-$Arch.zip"
$tempRoot = [System.IO.Path]::GetTempPath()
$tempDir = Join-Path $tempRoot ("lc-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tempDir -Force | Out-Null

try {
    $archivePath = Join-Path $tempDir $archive
    $checksumPath = Join-Path $tempDir "$archive.sha256"
    Write-Host "Downloading $Version for windows/$Arch..."
    Invoke-WebRequest -UseBasicParsing -Uri "$base/$archive" -OutFile $archivePath
    Invoke-WebRequest -UseBasicParsing -Uri "$base/$archive.sha256" -OutFile $checksumPath

    $checksumLine = (Get-Content -Path $checksumPath -Raw).Trim()
    $expected = ($checksumLine -split "\s+")[0].ToLowerInvariant()
    $actual = (Get-FileHash -Path $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actual -ne $expected) {
        throw "SHA-256 verification failed for $archive"
    }

    Expand-Archive -Path $archivePath -DestinationPath $tempDir -Force
    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    foreach ($name in @("lc.exe", "lcd.exe")) {
        $binary = Join-Path $tempDir "lc-windows-$Arch\$name"
        if (-not (Test-Path -Path $binary -PathType Leaf)) {
            throw "Archive is missing $name"
        }
        $target = Join-Path $InstallDir $name
        Copy-Item -Path $binary -Destination $target -Force
        Write-Host "Installed $target"
    }

    if ($AddToPath) {
        $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
        $entries = @()
        if (-not [string]::IsNullOrWhiteSpace($userPath)) {
            $entries = $userPath.Split(";") | Where-Object { $_ -ne "" }
        }
        if ($entries -notcontains $InstallDir) {
            [Environment]::SetEnvironmentVariable("Path", (($entries + $InstallDir) -join ";"), "User")
        }
        $env:Path = "$InstallDir;$env:Path"
        Write-Host "Added $InstallDir to the user PATH. Open a new terminal before calling lc."
    } else {
        Write-Host "To run lc from any terminal, add this directory to PATH:"
        Write-Host "  $InstallDir"
    }
} finally {
    Remove-Item -Path $tempDir -Recurse -Force -ErrorAction SilentlyContinue
}
