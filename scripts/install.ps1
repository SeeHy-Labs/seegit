#Requires -Version 5.1
<#
.SYNOPSIS
    Install `seegit` on Windows from GitHub Releases with SHA-256 verification.
.DESCRIPTION
    Downloads the matching Windows release archive and `checksums.txt`,
    verifies the SHA-256 digest before extracting, installs `seegit.exe` to
    `$env:LOCALAPPDATA\seegit\bin` (or `-InstallDir`), and adds the directory
    to the current user's PATH unless `-NoPathUpdate` is specified.
#>
[CmdletBinding()]
param(
    [string]$Version = $env:SEEGIT_VERSION,
    [string]$InstallDir = $(if ($env:SEEGIT_INSTALL_DIR) { $env:SEEGIT_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "seegit\bin" }),
    [string]$Repo = $(if ($env:SEEGIT_REPO) { $env:SEEGIT_REPO } else { "SeeHy-Labs/seegit" }),
    [switch]$NoPathUpdate,
    [switch]$Help
)

$ErrorActionPreference = "Stop"

if ($Help) {
    Get-Help $MyInvocation.MyCommand.Path -Detailed
    exit 0
}

try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {
    # Ignore if runtime already enforces modern TLS defaults.
}

function Get-TargetArch {
    try {
        $osArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
        switch ($osArch) {
            "x64"   { return "amd64" }
            "arm64" { return "arm64" }
        }
    } catch {
        # Fallback for older .NET environments.
    }

    $procArch = ($env:PROCESSOR_ARCHITECTURE + "").ToUpperInvariant()
    switch ($procArch) {
        "AMD64" { return "amd64" }
        "ARM64" { return "arm64" }
        default { throw "Unsupported Windows architecture: $procArch" }
    }
}

function Resolve-LatestTag {
    param([string]$RepoSlug, [string]$GitHubBase, [string]$ApiBase)

    $latestUrl = "$GitHubBase/$RepoSlug/releases/latest"
    try {
        $req = [System.Net.HttpWebRequest]::Create($latestUrl)
        $req.Method = "HEAD"
        $req.AllowAutoRedirect = $false
        $req.UserAgent = "seegit-installer"
        $resp = $req.GetResponse()
        try {
            $loc = $resp.Headers["Location"]
        } finally {
            $resp.Close()
        }
        if ($loc -and $loc -match "/releases/tag/([^/?#]+)$") {
            return $Matches[1]
        }
    } catch [System.Net.WebException] {
        $webResp = $_.Exception.Response
        if ($webResp) {
            try {
                $loc = $webResp.Headers["Location"]
                if ($loc -and $loc -match "/releases/tag/([^/?#]+)$") {
                    return $Matches[1]
                }
            } finally {
                $webResp.Close()
            }
        }
    } catch {
        # Fall back to GitHub REST API below.
    }

    $headers = @{
        "Accept"     = "application/vnd.github+json"
        "User-Agent" = "seegit-installer"
    }
    $release = Invoke-RestMethod -Uri "$ApiBase/repos/$RepoSlug/releases/latest" -Headers $headers -UseBasicParsing
    if (-not $release.tag_name) {
        throw "Could not determine latest release tag for $RepoSlug"
    }
    return [string]$release.tag_name
}

$githubBase = if ($env:SEEGIT_GITHUB_BASE_URL) { $env:SEEGIT_GITHUB_BASE_URL.TrimEnd("/") } else { "https://github.com" }
$apiBase = if ($env:SEEGIT_API_BASE_URL) { $env:SEEGIT_API_BASE_URL.TrimEnd("/") } else { "https://api.github.com" }

$arch = Get-TargetArch
if ([string]::IsNullOrWhiteSpace($Version)) {
    $tag = Resolve-LatestTag -RepoSlug $Repo -GitHubBase $githubBase -ApiBase $apiBase
} else {
    $trimmed = $Version.Trim()
    if ($trimmed -match "[/\\\s]|\.\.") {
        throw "Invalid version string: '$Version'"
    }
    $tag = if ($trimmed.StartsWith("v", [System.StringComparison]::OrdinalIgnoreCase)) { "v" + $trimmed.Substring(1) } else { "v" + $trimmed }
}

$verNoV = $tag.TrimStart("v", "V")
$archiveName = "seegit_${verNoV}_windows_${arch}.zip"
$releaseBase = "$githubBase/$Repo/releases/download/$tag"
$archiveUrl = "$releaseBase/$archiveName"
$checksumsUrl = "$releaseBase/checksums.txt"

$tempDir = Join-Path ([IO.Path]::GetTempPath()) ("seegit-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tempDir -Force | Out-Null

try {
    $archivePath = Join-Path $tempDir $archiveName
    $checksumsPath = Join-Path $tempDir "checksums.txt"
    $extractDir = Join-Path $tempDir "extract"

    Write-Host "Downloading $archiveName (windows/$arch)..."
    Invoke-WebRequest -Uri $archiveUrl -OutFile $archivePath -UseBasicParsing
    Invoke-WebRequest -Uri $checksumsUrl -OutFile $checksumsPath -UseBasicParsing

    $expectedSha = $null
    foreach ($line in Get-Content -Path $checksumsPath) {
        if ($line -match "^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$") {
            if ($Matches[2] -eq $archiveName) {
                $expectedSha = $Matches[1].ToLowerInvariant()
                break
            }
        }
    }
    if (-not $expectedSha) {
        throw "Checksum entry for $archiveName not found in checksums.txt"
    }

    $actualSha = (Get-FileHash -Path $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualSha -ne $expectedSha) {
        throw "SHA-256 mismatch for $archiveName (expected $expectedSha, got $actualSha)"
    }
    Write-Host "Verified SHA-256 checksum: $actualSha"

    Expand-Archive -Path $archivePath -DestinationPath $extractDir -Force
    $extractedBin = Join-Path $extractDir "seegit.exe"
    if (-not (Test-Path -Path $extractedBin -PathType Leaf)) {
        throw "Expected seegit.exe missing inside $archiveName"
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $targetBin = Join-Path $InstallDir "seegit.exe"
    Copy-Item -Path $extractedBin -Destination $targetBin -Force
    Write-Host "Installed seegit.exe to $targetBin"

    if (-not $NoPathUpdate) {
        $normalizedTarget = $InstallDir.TrimEnd("\")
        $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
        $entries = @()
        if ($userPath) {
            $entries = $userPath -split ";" | Where-Object { $_ -and $_.Trim() -ne "" }
        }
        $alreadyInUserPath = $false
        foreach ($entry in $entries) {
            if ($entry.Trim().TrimEnd("\").Equals($normalizedTarget, [System.StringComparison]::OrdinalIgnoreCase)) {
                $alreadyInUserPath = $true
                break
            }
        }
        if (-not $alreadyInUserPath) {
            $newUserPath = if ($entries.Count -gt 0) { ($entries + $InstallDir) -join ";" } else { $InstallDir }
            [Environment]::SetEnvironmentVariable("Path", $newUserPath, "User")
            Write-Host "Added $InstallDir to your User PATH (restart new terminals to pick it up everywhere)."
        }

        $procEntries = ($env:Path -split ";") | Where-Object { $_ } | ForEach-Object { $_.Trim().TrimEnd("\") }
        if (-not ($procEntries -contains $normalizedTarget)) {
            $env:Path = "$InstallDir;$env:Path"
        }
    }

    try {
        & $targetBin version
    } catch {
        # Non-fatal if output fails in headless runner.
    }

    if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
        Write-Warning "git was not found on PATH. SeeGit requires Git >= 2.37 at runtime."
    }
} finally {
    Remove-Item -Path $tempDir -Recurse -Force -ErrorAction SilentlyContinue
}
