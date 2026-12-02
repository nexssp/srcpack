$ErrorActionPreference = 'Stop'
$repo = 'nexssp/srcpack'

$installerPath = Join-Path $PSScriptRoot '..\install.ps1'
$tokens = $null
$parseErrors = $null
$installerAst = [System.Management.Automation.Language.Parser]::ParseFile($installerPath, [ref]$tokens, [ref]$parseErrors)
if ($parseErrors.Count -gt 0) {
    throw "install.ps1 has PowerShell parse errors: $($parseErrors -join '; ')"
}

foreach ($functionName in @('Get-GitHubApiHeaders', 'Get-LatestTagFromRedirect', 'Get-ReleaseMetadata')) {
    $functionAst = $installerAst.Find({
        param($node)
        $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $functionName
    }, $true)
    if ($null -eq $functionAst) {
        throw "install.ps1 does not define $functionName."
    }
    . ([scriptblock]::Create($functionAst.Extent.Text))
}

$previousToken = $env:GITHUB_TOKEN
try {
    $env:GITHUB_TOKEN = 'test-token'
    $tokenHeaders = Get-GitHubApiHeaders
    if ($tokenHeaders.Authorization -ne 'Bearer test-token') {
        throw 'The PowerShell installer did not add GITHUB_TOKEN as a Bearer API header.'
    }
    $env:GITHUB_TOKEN = ''
    if ((Get-GitHubApiHeaders).ContainsKey('Authorization')) {
        throw 'The PowerShell installer added an Authorization header when GITHUB_TOKEN was empty.'
    }
} finally {
    if ($null -eq $previousToken) {
        Remove-Item Env:GITHUB_TOKEN -ErrorAction SilentlyContinue
    } else {
        $env:GITHUB_TOKEN = $previousToken
    }
}

$script:mockRedirectLocation = 'https://github.com/nexssp/srcpack/releases/tag/v1.2.3'
$script:redirectCallCount = 0
function Get-LatestReleaseRedirectLocation {
    $script:redirectCallCount++
    return $script:mockRedirectLocation
}

$script:mockApiFailure = $false
$script:lastRequestHeaders = $null
function Invoke-RestMethod {
    param($Method, $Uri, $Headers, $ErrorAction)
    $script:lastRequestHeaders = $Headers
    if ($script:mockApiFailure) { throw 'mock GitHub API failure' }
    return [pscustomobject]@{ tag_name = 'v9.9.9'; assets = @('mock-asset') }
}

if ((Get-LatestTagFromRedirect) -ne 'v1.2.3') {
    throw 'The PowerShell installer did not resolve the absolute latest-release redirect tag.'
}
$script:mockRedirectLocation = '/nexssp/srcpack/releases/tag/v2.0.0'
if ((Get-LatestTagFromRedirect) -ne 'v2.0.0') {
    throw 'The PowerShell installer did not resolve a relative latest-release redirect.'
}

foreach ($invalidLocation in @(
    'https://example.com/nexssp/srcpack/releases/tag/v1.2.3',
    'http://github.com/nexssp/srcpack/releases/tag/v1.2.3',
    'https://github.com/nexssp/srcpack/releases/latest',
    'https://github.com/nexssp/srcpack/releases/tag/v1.2.3/extra'
)) {
    $script:mockRedirectLocation = $invalidLocation
    $rejected = $false
    try {
        Get-LatestTagFromRedirect | Out-Null
    } catch {
        $rejected = $true
    }
    if (-not $rejected) {
        throw "The PowerShell installer accepted an invalid redirect: $invalidLocation"
    }
}

$script:mockRedirectLocation = 'https://github.com/nexssp/srcpack/releases/tag/v1.2.3'
$script:redirectCallCount = 0
$validateReleaseAssets = $true
$apiHeaders = Get-GitHubApiHeaders
$apiRelease = Get-ReleaseMetadata -ReleaseUri 'https://api.github.com/repos/nexssp/srcpack/releases/latest' -IsLatest $true -RequestedVersion 'latest' -RequestHeaders $apiHeaders -ValidateReleaseAssets ([ref]$validateReleaseAssets)
if ($apiRelease.tag_name -ne 'v9.9.9' -or $script:redirectCallCount -ne 0 -or -not $validateReleaseAssets) {
    throw 'The PowerShell installer did not preserve the successful GitHub API release response.'
}
if ($null -eq $script:lastRequestHeaders -or $script:lastRequestHeaders['Accept'] -ne 'application/vnd.github+json') {
    throw 'The PowerShell installer did not pass its API headers to Invoke-RestMethod.'
}

$script:mockApiFailure = $true
$script:redirectCallCount = 0
$script:mockRedirectLocation = 'https://github.com/nexssp/srcpack/releases/tag/v2.0.0'
$validateReleaseAssets = $true
$fallbackRelease = Get-ReleaseMetadata -ReleaseUri 'https://api.github.com/repos/nexssp/srcpack/releases/latest' -IsLatest $true -RequestedVersion 'latest' -RequestHeaders $apiHeaders -ValidateReleaseAssets ([ref]$validateReleaseAssets)
if ($fallbackRelease.tag_name -ne 'v2.0.0' -or $fallbackRelease.assets.Count -ne 0 -or $validateReleaseAssets -or $script:redirectCallCount -ne 1) {
    throw 'The PowerShell installer did not use the redirect fallback after the GitHub API failed.'
}

$script:redirectCallCount = 0
$versionError = $null
try {
    Get-ReleaseMetadata -ReleaseUri 'https://api.github.com/repos/nexssp/srcpack/releases/tags/v2.0.0' -IsLatest $false -RequestedVersion '2.0.0' -RequestHeaders $apiHeaders -ValidateReleaseAssets ([ref]$validateReleaseAssets) | Out-Null
} catch {
    $versionError = $_.Exception.Message
}
if ($versionError -notlike '*Could not find or read srcpack release*' -or $script:redirectCallCount -ne 0) {
    throw 'The PowerShell installer did not keep explicit-version API failures separate from latest-release fallback.'
}

$script:mockRedirectLocation = 'https://example.com/nexssp/srcpack/releases/tag/v2.0.0'
$failureMessage = $null
try {
    Get-ReleaseMetadata -ReleaseUri 'https://api.github.com/repos/nexssp/srcpack/releases/latest' -IsLatest $true -RequestedVersion 'latest' -RequestHeaders $apiHeaders -ValidateReleaseAssets ([ref]$validateReleaseAssets) | Out-Null
} catch {
    $failureMessage = $_.Exception.Message
}
if ($failureMessage -notlike '*-Version <version>*') {
    throw "The PowerShell latest-release failure did not include a -Version recovery hint: $failureMessage"
}

Write-Host 'PowerShell installer fallback tests passed'
