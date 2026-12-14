# nod bootstrap installer for Windows (odd/tasks/distribution.md T3/S2).
#
# Downloads the core binary from a GitHub Release (blak0p/nod, tag core-v*),
# verifies it against checksums.txt, installs it to %LOCALAPPDATA%\nod\bin,
# adds that directory to the user PATH and prints the next step.
#
# Usage:
#   irm https://raw.githubusercontent.com/blak0p/nod/main/install.ps1 | iex
#   .\install.ps1 -Version 1.2.3
[CmdletBinding()]
param(
    [string]$Version = $env:NOD_INSTALL_VERSION
)

$ErrorActionPreference = 'Stop'

$Repo = 'blak0p/nod'
$BaseUrl = if ($env:NOD_INSTALL_BASE_URL) { $env:NOD_INSTALL_BASE_URL } else { 'https://github.com' }
$ApiUrl = if ($env:NOD_INSTALL_API_URL) { $env:NOD_INSTALL_API_URL } else { 'https://api.github.com' }
$InstallDir = if ($env:NOD_INSTALL_DIR) { $env:NOD_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'nod\bin' }

# Accept "X.Y.Z" or "core-vX.Y.Z"; normalize to the tag form.
if ($Version) {
    if ($Version -notlike 'core-v*') {
        $Version = 'core-v' + $Version.TrimStart('v')
    }
}

# OS and architecture, as GitHub release asset names use them.
$Goos = 'windows'
$Goarch = switch ($env:PROCESSOR_ARCHITECTURE) {
    'AMD64' { 'amd64' }
    'ARM64' { 'arm64' }
    default { throw "unsupported architecture: $($env:PROCESSOR_ARCHITECTURE)" }
}
$Asset = "nod-$Goos-$Goarch.exe"

$Tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("nod-install-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $Tmp | Out-Null

try {
    # Resolve the version: -Version/NOD_INSTALL_VERSION, else the latest
    # release whose tag starts with core-v (the API lists newest first).
    if (-not $Version) {
        $releases = Invoke-RestMethod "$ApiUrl/repos/$Repo/releases`?per_page=30"
        $Version = ($releases | Where-Object { $_.tag_name -like 'core-v*' } | Select-Object -First 1).tag_name
        if (-not $Version) { throw "could not find a core-v* release of $Repo; pass -Version X.Y.Z" }
    }

    $Base = "$BaseUrl/$Repo/releases/download/$Version"
    Invoke-WebRequest "$Base/$Asset" -OutFile (Join-Path $Tmp $Asset)
    Invoke-WebRequest "$Base/checksums.txt" -OutFile (Join-Path $Tmp 'checksums.txt')

    # Verify the checksum. Fail closed: anything but an exact match aborts and
    # nothing is installed. checksums.txt lines are "<hash>  <asset>".
    $line = Get-Content (Join-Path $Tmp 'checksums.txt') | Where-Object { ($_ -split '\s+', 2)[1] -eq $Asset } | Select-Object -First 1
    if (-not $line) { throw "checksums.txt has no entry for $Asset" }
    $expected = ($line -split '\s+', 2)[0].Trim().ToLowerInvariant()
    $actual = (Get-FileHash -Algorithm SHA256 (Join-Path $Tmp $Asset)).Hash.ToLowerInvariant()
    if ($expected -ne $actual) {
        throw "checksum mismatch for ${Asset}: expected $expected, got $actual; nothing was installed"
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    # Install via Move-Item so a running nod is never overwritten in place.
    Move-Item (Join-Path $Tmp $Asset) (Join-Path $InstallDir 'nod.exe') -Force

    # Add the install directory to the user PATH if it is missing.
    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $pathEntries = @($userPath -split ';' | Where-Object { $_ })
    if ($pathEntries -notcontains $InstallDir) {
        [Environment]::SetEnvironmentVariable('Path', (($pathEntries + $InstallDir) -join ';'), 'User')
        $env:Path = "$env:Path;$InstallDir"
        Write-Host "install: added $InstallDir to your user PATH"
    }
    elseif (($env:Path -split ';') -notcontains $InstallDir) {
        Write-Host "install: warning: $InstallDir is not on this session's PATH; open a new terminal"
    }

    Write-Host "install: installed nod ($Version) to $InstallDir\nod.exe"
    Write-Host 'next: run "nod setup" to configure your agents'
}
finally {
    Remove-Item -Recurse -Force $Tmp -ErrorAction SilentlyContinue
}
