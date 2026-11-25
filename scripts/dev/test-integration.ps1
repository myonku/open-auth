
[CmdletBinding()]
param(
    [string]$EnvFile,
    [switch]$Race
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
    try {
        $flags = @('-mod=readonly', '-count=1', '-v')
        if ($Race) { $flags += '-race' }
        & go -C $backend test @flags ./...
        if ($LASTEXITCODE -ne 0) { throw 'Integration tests failed.' }
    } finally {
        if (!$settings['OPEN_AUTH_INTEGRATION_MYSQL_DSN']) {
            Remove-Item Env:OPEN_AUTH_INTEGRATION_MYSQL_DSN -ErrorAction SilentlyContinue
        }
    }
}
