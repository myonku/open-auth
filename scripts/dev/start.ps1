
[CmdletBinding()]
param([string]$EnvFile)

$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'environment.psm1')
$EnvFile = Get-DevelopmentEnvPath $EnvFile
if (!(Test-Path -LiteralPath $EnvFile -PathType Leaf)) {
    throw 'Local configuration is missing. Run scripts/dev/setup.ps1 first.'
}
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$frontend = Join-Path $root 'web/frontend'
$backend = Join-Path $root 'backend'

Invoke-WithDevelopmentEnvironment $EnvFile {
    param($settings)

    foreach ($name in 'OPEN_AUTH_ADMIN_CONFIG_VERSION', 'OPEN_AUTH_ADMIN_LOGIN', 'OPEN_AUTH_ADMIN_PASSWORD',
        'OPEN_AUTH_PLATFORM_SECRET', 'OPEN_AUTH_SIGNING_KEYRING', 'OPEN_AUTH_FINGERPRINT_KEYRING', 'OPEN_AUTH_ENVELOPE_KEY') {
        if (!$settings[$name]) { throw "$name is required in the local configuration." }
    }
    if (!(Test-Path -LiteralPath (Join-Path $frontend 'node_modules/.package-lock.json'))) {
        & npm --prefix $frontend ci
        if ($LASTEXITCODE -ne 0) { throw 'Frontend dependencies could not be installed.' }
    }
    & npm --prefix $frontend run build
    if ($LASTEXITCODE -ne 0) { throw 'The frontend build failed.' }

    & go -C $backend run -mod=readonly ./cmd/open-auth serve `
        -config (Join-Path $root 'config.toml') -frontend (Join-Path $frontend 'dist')
    if ($LASTEXITCODE -ne 0) { throw 'OpenAuth exited with an error.' }
}
