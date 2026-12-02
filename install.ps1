[CmdletBinding()]
param(
    [string]$Version,
    [string]$InstallDir,
    [switch]$NoPathUpdate
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2.0

$repo = 'nexssp/srcpack'
$apiBase = 'https://api.github.com/repos/nexssp/srcpack'

function Get-GitHubApiHeaders {
    $requestHeaders = @{ 'User-Agent' = 'srcpack-installer'; 'Accept' = 'application/vnd.github+json' }
    if (-not [string]::IsNullOrWhiteSpace($env:GITHUB_TOKEN)) {
        $requestHeaders.Authorization = "Bearer $env:GITHUB_TOKEN"
    }
    return $requestHeaders
}

$headers = Get-GitHubApiHeaders

if ([string]::IsNullOrWhiteSpace($Version)) { $Version = $env:SRCPACK_VERSION }
if ([string]::IsNullOrWhiteSpace($Version)) { $Version = 'latest' }
if ([string]::IsNullOrWhiteSpace($InstallDir)) { $InstallDir = $env:SRCPACK_INSTALL_DIR }
if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    $localAppData = [Environment]::GetFolderPath([Environment+SpecialFolder]::LocalApplicationData)
    if ([string]::IsNullOrWhiteSpace($localAppData)) { throw 'Could not determine the current user LocalApplicationData directory.' }
    $InstallDir = Join-Path $localAppData 'Programs\srcpack'
}
if ($env:SRCPACK_NO_PATH_UPDATE -eq '1') { $NoPathUpdate = $true }

# Windows PowerShell 5.1 may otherwise negotiate an obsolete TLS version.
try { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 } catch { }

$nativeArch = $env:PROCESSOR_ARCHITEW6432
if ([string]::IsNullOrWhiteSpace($nativeArch)) { $nativeArch = $env:PROCESSOR_ARCHITECTURE }
if ([string]::IsNullOrWhiteSpace($nativeArch)) { throw 'Could not determine the native Windows architecture.' }
switch -Regex ($nativeArch.ToUpperInvariant()) {
    '^AMD64$|^X64$' { $goarch = 'amd64'; break }
    '^ARM64$' { throw 'The current srcpack release workflow does not publish a Windows ARM64 archive.' }
    default { throw "Unsupported Windows architecture '$nativeArch'; currently supported: amd64." }
}

function Get-LatestReleaseRedirectLocation {
    $request = [System.Net.HttpWebRequest]::Create("https://github.com/$repo/releases/latest")
    $request.Method = 'HEAD'
    $request.UserAgent = 'srcpack-installer'
    $request.AllowAutoRedirect = $false
    $request.Timeout = 30000
    $response = $null
    try {
        $response = $request.GetResponse()
    } catch [System.Net.WebException] {
        $response = $_.Exception.Response
    }
    if ($null -eq $response) { throw 'GitHub did not return a release redirect response.' }
    try {
        $statusCode = [int]$response.StatusCode
        if ($statusCode -notin @(301, 302, 303, 307, 308)) {
            throw "GitHub did not redirect to the latest release (HTTP $statusCode)."
        }
        return [string]$response.Headers['Location']
    } finally {
        $response.Close()
    }
}

function Get-LatestTagFromRedirect {
    $location = Get-LatestReleaseRedirectLocation
    if ([string]::IsNullOrWhiteSpace($location)) { throw 'GitHub did not provide a release redirect location.' }
    if ($location.StartsWith('/')) { $location = "https://github.com$location" }
    try {
        $uri = [Uri]$location
    } catch {
        throw "GitHub returned an invalid latest-release redirect location: $location"
    }
    if ($uri.Scheme -ne 'https' -or $uri.Host -ne 'github.com' -or $uri.Port -ne 443 -or -not [string]::IsNullOrEmpty($uri.UserInfo)) {
        throw "Unexpected latest-release redirect destination '$location'."
    }
    $tagPattern = '^/' + [regex]::Escape($repo) + '/releases/tag/(v[A-Za-z0-9][A-Za-z0-9._-]*)/?$'
    $match = [regex]::Match($uri.AbsolutePath, $tagPattern)
    if (-not $match.Success) { throw "Could not read a release tag from redirect '$location'." }
    return $match.Groups[1].Value
}

function Get-ReleaseMetadata {
    param(
        [string]$ReleaseUri,
        [bool]$IsLatest,
        [string]$RequestedVersion,
        [hashtable]$RequestHeaders,
        [ref]$ValidateReleaseAssets
    )

    try {
        return Invoke-RestMethod -Method Get -Uri $ReleaseUri -Headers $RequestHeaders -ErrorAction Stop
    } catch {
        $apiError = $_.Exception.Message
        if (-not $IsLatest) {
            throw "Could not find or read srcpack release '$RequestedVersion' at GitHub: $apiError"
        }
        try {
            $tag = Get-LatestTagFromRedirect
            $ValidateReleaseAssets.Value = $false
            return [pscustomobject]@{ tag_name = $tag; assets = @() }
        } catch {
            $redirectError = $_.Exception.Message
            throw "Could not resolve the latest srcpack release through the GitHub API or releases/latest redirect. Specify -Version <version> to install a known release. API error: $apiError. Redirect error: $redirectError"
        }
    }
}

if ($Version -ieq 'latest') {
    $releaseUri = "$apiBase/releases/latest"
} else {
    $requestedVersion = $Version.Trim()
    if ($requestedVersion -notmatch '^(v)?[A-Za-z0-9][A-Za-z0-9._-]*$') {
        throw "Invalid version '$Version'. Use a tag such as v0.2.0 or a version such as 0.2.0."
    }
    if ($requestedVersion.StartsWith('v', [StringComparison]::OrdinalIgnoreCase)) {
        $tag = "v$($requestedVersion.Substring(1))"
    } else {
        $tag = "v$requestedVersion"
    }
    $releaseUri = "$apiBase/releases/tags/$tag"
}

$validateReleaseAssets = $true
$release = Get-ReleaseMetadata -ReleaseUri $releaseUri -IsLatest ($Version -ieq 'latest') -RequestedVersion $Version -RequestHeaders $headers -ValidateReleaseAssets ([ref]$validateReleaseAssets)

$tag = [string]$release.tag_name
if ($tag -notmatch '^v([A-Za-z0-9][A-Za-z0-9._-]*)$') { throw "Unexpected release tag '$tag'." }
$releaseVersion = $tag.Substring(1)
$archiveName = "srcpack_${releaseVersion}_windows_${goarch}.zip"
$checksumsName = "srcpack_${releaseVersion}_checksums.txt"
if ($validateReleaseAssets) {
    $assetNames = @($release.assets | ForEach-Object { [string]$_.name })
    if ($assetNames -notcontains $archiveName) {
        throw "Release $tag does not publish $archiveName. Check the release assets and supported Windows architectures."
    }
    if ($assetNames -notcontains $checksumsName) { throw "Release $tag does not publish $checksumsName." }
}

$tempRoot = Join-Path ([IO.Path]::GetTempPath()) ("srcpack-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tempRoot -Force | Out-Null
try {
    $archivePath = Join-Path $tempRoot $archiveName
    $checksumsPath = Join-Path $tempRoot $checksumsName
    $unpackDir = Join-Path $tempRoot 'unpacked'
    $releaseBase = "https://github.com/$repo/releases/download/$tag"

    $webParams = @{
        Headers = @{ 'User-Agent' = 'srcpack-installer' }
        ErrorAction = 'Stop'
    }
    if ($PSVersionTable.PSVersion.Major -lt 6) { $webParams.UseBasicParsing = $true }
    try {
        Invoke-WebRequest @webParams -Uri "$releaseBase/$archiveName" -OutFile $archivePath | Out-Null
        Invoke-WebRequest @webParams -Uri "$releaseBase/$checksumsName" -OutFile $checksumsPath | Out-Null
    } catch {
        throw "Could not download the archive or checksums for release $tag`: $($_.Exception.Message)"
    }

    $pattern = '^([0-9a-fA-F]{64})\s+\*?' + [regex]::Escape($archiveName) + '$'
    $expectedHash = $null
    foreach ($line in [IO.File]::ReadAllLines($checksumsPath)) {
        if ($line -match $pattern) {
            $expectedHash = $Matches[1].ToLowerInvariant()
            break
        }
    }
    if ([string]::IsNullOrWhiteSpace($expectedHash)) { throw "$checksumsName has no valid SHA-256 entry for $archiveName." }
    $actualHash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualHash -ne $expectedHash) { throw "SHA-256 verification failed for $archiveName." }

    Expand-Archive -LiteralPath $archivePath -DestinationPath $unpackDir -Force
    $sourceBinary = Join-Path $unpackDir 'srcpack.exe'
    if (-not (Test-Path -LiteralPath $sourceBinary -PathType Leaf)) { throw "The release archive does not contain srcpack.exe at its root." }

    $null = & $sourceBinary --help 2>&1
    if ($LASTEXITCODE -ne 0) { throw 'The downloaded srcpack.exe did not pass its --help smoke test.' }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $destination = Join-Path $InstallDir 'srcpack.exe'
    $stagedBinary = Join-Path $InstallDir 'srcpack.exe.new'
    Copy-Item -LiteralPath $sourceBinary -Destination $stagedBinary -Force
    Move-Item -LiteralPath $stagedBinary -Destination $destination -Force

    $pathUpdateSucceeded = $true
    if (-not $NoPathUpdate) {
        $normalizedInstallDir = [IO.Path]::GetFullPath($InstallDir).TrimEnd('\')
        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        $pathEntries = @()
        if (-not [string]::IsNullOrWhiteSpace($userPath)) {
            $pathEntries = @($userPath -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
        }
        $alreadyInUserPath = $false
        foreach ($entry in $pathEntries) {
            if ([string]::Equals($entry.Trim().TrimEnd('\'), $normalizedInstallDir, [StringComparison]::OrdinalIgnoreCase)) {
                $alreadyInUserPath = $true
                break
            }
        }
        if (-not $alreadyInUserPath) {
            try {
                $newUserPath = (@($pathEntries) + $normalizedInstallDir) -join ';'
                [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
            } catch {
                $pathUpdateSucceeded = $false
                Write-Warning "Installed srcpack, but could not update the user PATH: $($_.Exception.Message)"
            }
        }
        if (($env:Path -split ';') -notcontains $normalizedInstallDir) { $env:Path = "$normalizedInstallDir;$env:Path" }
    }

    Write-Host "Installed srcpack $tag to $destination"
    if ($NoPathUpdate) {
        Write-Host "Run it with: `"$destination`" --help"
    } elseif ($pathUpdateSucceeded) {
        Write-Host 'The user PATH is configured. Existing terminal apps or their parent processes may need a restart (or sign-out) to pick up the change.'
        Write-Host 'Try: srcpack --help'
    } else {
        Write-Host "PATH update failed. To run srcpack now: & `"$destination`" --help"
        Write-Host "Add this directory to your user PATH manually: $normalizedInstallDir"
    }
} finally {
    if (Test-Path -LiteralPath $tempRoot) { Remove-Item -LiteralPath $tempRoot -Recurse -Force }
}
