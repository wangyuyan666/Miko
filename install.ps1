$ErrorActionPreference = "Stop"

$Repo = "wangyuyan666/Miko"
$InstallDir = Join-Path $env:USERPROFILE ".miko\bin"
$BinaryPath = Join-Path $InstallDir "miko.exe"

function Get-Arch {
    $arch = $env:PROCESSOR_ARCHITECTURE
    switch ($arch) {
        "AMD64" { return "amd64" }
        "ARM64" { return "arm64" }
        default { throw "Unsupported architecture: $arch" }
    }
}

function Add-ToUserPath($Dir) {
    $current = [Environment]::GetEnvironmentVariable("Path", "User")
    if (-not $current) { $current = "" }
    $parts = $current.Split(";") | Where-Object { $_ -ne "" }
    if ($parts -notcontains $Dir) {
        $newPath = ($parts + $Dir) -join ";"
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        $env:Path = "$Dir;$env:Path"
        Write-Host "Added $Dir to user PATH."
    } elseif ($env:Path -notlike "*$Dir*") {
        $env:Path = "$Dir;$env:Path"
    }
}

$Arch = Get-Arch
$Asset = "miko_windows_${Arch}.zip"
$DownloadUrl = "https://github.com/${Repo}/releases/latest/download/${Asset}"

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("miko-install-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TmpDir -Force | Out-Null
New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null

try {
    $ZipPath = Join-Path $TmpDir $Asset
    Write-Host "Downloading $Asset..."
    $Downloaded = $false
    try {
        Invoke-WebRequest -Uri $DownloadUrl -OutFile $ZipPath -UseBasicParsing
        Expand-Archive -Path $ZipPath -DestinationPath $TmpDir -Force
        $ExtractedBin = Join-Path $TmpDir "miko.exe"
        if (Test-Path $ExtractedBin) {
            if (Test-Path $BinaryPath) {
                $OldPath = "$BinaryPath.old"
                Remove-Item $OldPath -Force -ErrorAction SilentlyContinue
                Move-Item $BinaryPath $OldPath -Force -ErrorAction SilentlyContinue
            }
            Copy-Item $ExtractedBin $BinaryPath -Force
            $Downloaded = $true
        }
    } catch {
        Write-Host "Prebuilt release not found for windows/$Arch; falling back to building from source..."
    }

    if (-not $Downloaded) {
        if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
            throw "Go is not installed and no prebuilt Windows release binary was found."
        }
        $SrcDir = Join-Path $TmpDir "src"
        git clone --depth 1 "https://github.com/${Repo}.git" $SrcDir
        Push-Location $SrcDir
        try {
            go build -trimpath -ldflags="-s -w" -o $BinaryPath ./cmd/miko
        } finally {
            Pop-Location
        }
    }

    Add-ToUserPath $InstallDir
    Write-Host "Installed miko to $BinaryPath"

    & $BinaryPath init
    Write-Host ""
    Write-Host "miko installed successfully! Launching miko..."
    & $BinaryPath
} finally {
    Remove-Item $TmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
