[CmdletBinding()]
param(
    [string] $OutputDirectory,
    [string] $Go = 'go'
)

$ErrorActionPreference = 'Stop'
$source = Split-Path $PSScriptRoot -Parent
if (!$OutputDirectory) {
    $OutputDirectory = Join-Path $source 'dist\windows-amd64'
}
$OutputDirectory = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDirectory)
$goCommand = (Get-Command $Go -CommandType Application -ErrorAction Stop).Source
$previousEnvironment = @{}
foreach ($name in @('GOOS', 'GOARCH', 'CGO_ENABLED')) {
    $previousEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
Push-Location -LiteralPath $source
try {
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    & $goCommand build -trimpath -ldflags '-H=windowsgui' -o (Join-Path $OutputDirectory 'mihomo-node-picker.exe') .
    if ($LASTEXITCODE -ne 0) { throw "Go build failed ($LASTEXITCODE)." }
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'start-with-clash.bat') -Destination $OutputDirectory
    Copy-Item -LiteralPath (Join-Path $source 'LICENSE'), (Join-Path $source 'THIRD_PARTY_NOTICES.txt') -Destination $OutputDirectory
    $config = Join-Path $OutputDirectory 'config.yaml'
    if (!(Test-Path -LiteralPath $config)) {
        Copy-Item -LiteralPath (Join-Path $source 'config.windows.yaml') -Destination $config
    }
    Write-Output $OutputDirectory
} finally {
    Pop-Location
    foreach ($name in $previousEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousEnvironment[$name], 'Process')
    }
}
