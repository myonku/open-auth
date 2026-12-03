
[CmdletBinding()]
param([string]$EnvFile)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
Import-Module (Join-Path $root 'scripts/dev/environment.psm1')
$EnvFile = Get-DevelopmentEnvPath $EnvFile
$compose = Get-DevelopmentComposeArgs $EnvFile
$schema = Join-Path $root 'schemas/mysql'
$expectedVersion = '10'

Invoke-WithDevelopmentEnvironment $EnvFile {
    param($settings)

    $database = $settings['OPEN_AUTH_DEV_DATABASE']
    $mysql = 'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot --default-character-set=utf8mb4 --batch --skip-column-names "$@"'
    $exec = @('exec', '-T', 'mysql', 'sh', '-c', $mysql, 'mysql')
    "CREATE DATABASE IF NOT EXISTS $database;" | & docker @compose @exec
    if ($LASTEXITCODE -ne 0) { throw 'Could not create the local application database.' }

    $exec += $database
    $tableCount = 'SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE();' |
        & docker @compose @exec
    if ($LASTEXITCODE -ne 0) { throw 'Could not inspect the local application database.' }

    if ($tableCount -eq '0') {
        $parts = foreach ($file in Get-Content -LiteralPath (Join-Path $schema 'baseline.txt') -Encoding utf8) {
            if ($file -notmatch '^[0-9]{3}_[a-z_]+\.sql$') { throw "Invalid baseline entry $file." }
            Get-Content -LiteralPath (Join-Path $schema $file) -Raw -Encoding utf8
        }
        if (!$parts) { throw 'The baseline manifest is empty.' }
        ($parts -join [Environment]::NewLine) | & docker @compose @exec
        if ($LASTEXITCODE -ne 0) { throw 'Baseline initialization failed. Inspect the SQL error before retrying.' }
    }
    $hasBaseline = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='schema_baseline';" |
        & docker @compose @exec
    if ($LASTEXITCODE -ne 0 -or $hasBaseline -ne '1') { throw 'The local database has tables without a recognized baseline.' }
    $version = 'SELECT baseline_version FROM schema_baseline WHERE singleton=1;' | & docker @compose @exec
    if ($LASTEXITCODE -ne 0 -or $version -ne $expectedVersion) {
        throw "The local database requires baseline $expectedVersion. See schemas/README.md for upgrades."
    }
    Write-Output "Database $database is ready at baseline $version."

    $datasetId = 'SELECT BIN_TO_UUID(dataset_id) FROM avatar_storage_owner WHERE singleton=1;' | & docker @compose @exec
    if ($LASTEXITCODE -ne 0 -or $datasetId -cnotmatch '^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$') {
        throw 'The local database has no valid avatar dataset identity.'
    }
    $mongo = 'exec mongosh --quiet --username "$MONGO_INITDB_ROOT_USERNAME" --password "$MONGO_INITDB_ROOT_PASSWORD" --authenticationDatabase admin "$@"'
    $mongoDatabase = $settings['OPEN_AUTH_MONGO_DATABASE']
    $collection = Get-Content -LiteralPath (Join-Path $root 'schemas/mongo/001_avatar.js') -Raw -Encoding utf8
    $pair = Get-Content -LiteralPath (Join-Path $root 'schemas/mongo/002_avatar_storage_owner.js') -Raw -Encoding utf8
    @"
const avatarDatasetId = '$datasetId';
if (db.getCollectionInfos({ name: 'avatar_blob' }).length === 0) {
$collection
}
$pair
"@ | & docker @compose exec -T mongo sh -c $mongo mongosh $mongoDatabase --file /dev/stdin
    if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the paired local avatar database.' }
    Write-Output "Avatar database $mongoDatabase is paired with $database."
}
