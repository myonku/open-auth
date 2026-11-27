
[CmdletBinding()]
param(
    [string]$EnvFile,
    [switch]$Race,
    [switch]$ConsoleBrowser,
    [string]$ChromiumExecutable,
    [string]$EvidenceDirectory
)

$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'environment.psm1')
$EnvFile = Get-DevelopmentEnvPath $EnvFile
$backend = (Resolve-Path (Join-Path $PSScriptRoot '../../backend')).Path
$compose = Get-DevelopmentComposeArgs $EnvFile

Invoke-WithDevelopmentEnvironment $EnvFile {
    param($settings)

    & docker @compose up -d --wait mysql mongo
    if ($LASTEXITCODE -ne 0) { throw 'The local MySQL or MongoDB server did not become healthy.' }
    if (!$settings['OPEN_AUTH_INTEGRATION_MYSQL_DSN']) {
        $env:OPEN_AUTH_INTEGRATION_MYSQL_DSN = $settings['OPEN_AUTH_MYSQL_DSN']
    }
    if ($ConsoleBrowser) {
        $env:OPEN_AUTH_P04_BROWSER = '1'
        if ($ChromiumExecutable) { $env:OPEN_AUTH_P04_CHROMIUM = $ChromiumExecutable }
        if ($EvidenceDirectory) { $env:OPEN_AUTH_P04_EVIDENCE = $EvidenceDirectory }
    }
    try {
        $flags = @('-mod=readonly', '-count=1', '-v')
        if ($Race) { $flags += '-race' }
        & go -C $backend test @flags ./...
        if ($LASTEXITCODE -ne 0) { throw 'Integration tests failed.' }
    } finally {
        if ($ConsoleBrowser) {
            Remove-Item -Path Env:OPEN_AUTH_P04_BROWSER, Env:OPEN_AUTH_P04_CHROMIUM, Env:OPEN_AUTH_P04_EVIDENCE -ErrorAction SilentlyContinue
        }
        if (!$settings['OPEN_AUTH_INTEGRATION_MYSQL_DSN']) {
            Remove-Item Env:OPEN_AUTH_INTEGRATION_MYSQL_DSN -ErrorAction SilentlyContinue
        }
    }
}
