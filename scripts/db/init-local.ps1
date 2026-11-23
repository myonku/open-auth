[CmdletBinding()]
param(
    [ValidatePattern('^open_auth_m[12](?:_[a-z0-9_]{1,48})?$')]
    [string]$Database
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$schema = Join-Path $root 'schemas/mysql'
$mysql = 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot --default-character-set=utf8mb4 --batch --skip-column-names "$MYSQL_DATABASE"'
$compose = @('compose', '--project-directory', $root, '-f', (Join-Path $root 'compose.dev.yaml'))
$exec = @('exec', '-T')
if ($Database) {
    $serverMysql = 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot --batch'
    "CREATE DATABASE IF NOT EXISTS $Database;" | & docker @compose @exec mysql sh -c $serverMysql
    if ($LASTEXITCODE -ne 0) {
        throw 'Could not create the local milestone database.'
    }
    $exec += @('-e', "MYSQL_DATABASE=$Database")
}

$tableCount = 'SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE();' |
    & docker @compose @exec mysql sh -c $mysql
if ($LASTEXITCODE -ne 0) {
    throw 'Could not inspect the local database. Start Compose and wait for MySQL to be healthy.'
}
if ($tableCount -ne '0') {
    throw 'The local database already contains tables. The baseline requires an empty database.'
}

$parts = foreach ($file in Get-Content -LiteralPath (Join-Path $schema 'baseline.txt') -Encoding utf8) {
    if ($file -notmatch '^[0-9]{3}_[a-z_]+\.sql$') {
        throw "Invalid baseline entry: $file"
    }
    Get-Content -LiteralPath (Join-Path $schema $file) -Raw -Encoding utf8
}
if (-not $parts) {
    throw 'The baseline manifest is empty.'
}
($parts -join [Environment]::NewLine) | & docker @compose @exec mysql sh -c $mysql
if ($LASTEXITCODE -ne 0) {
    throw 'Baseline application failed. Inspect the SQL error and use an empty local database for the next attempt.'
}
$baselineVersion = 'SELECT baseline_version FROM schema_baseline WHERE singleton=1;' |
    & docker @compose @exec mysql sh -c $mysql
if ($LASTEXITCODE -ne 0 -or $baselineVersion -ne '3') {
    throw 'Could not verify baseline version 3.'
}
Write-Output 'MySQL baseline version 3 applied.'
