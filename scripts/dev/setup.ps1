
[CmdletBinding()]
param(
    [string]$EnvFile,
    [switch]$PrepareOnly
)

$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'environment.psm1')
$EnvFile = Get-DevelopmentEnvPath $EnvFile
New-DevelopmentEnv $EnvFile
if ($PrepareOnly) { return }

$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$compose = Get-DevelopmentComposeArgs $EnvFile
Invoke-WithDevelopmentEnvironment $EnvFile {
    & docker @compose up -d --wait
    if ($LASTEXITCODE -ne 0) { throw 'Local dependencies did not become healthy.' }
}
& (Join-Path $root 'scripts/db/init-local.ps1') -EnvFile $EnvFile
