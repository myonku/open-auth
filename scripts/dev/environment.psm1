
Set-StrictMode -Version Latest

$script:ProjectRoot = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path

function Get-DevelopmentEnvPath {
    param([string]$Path)

    if (!$Path) { return (Join-Path $script:ProjectRoot '.env.development') }
    return $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Path)
}

function Read-DevelopmentEnv {
    param([Parameter(Mandatory)][string]$Path)

    $values = [ordered]@{}
    $number = 0
    foreach ($line in Get-Content -LiteralPath $Path -Encoding utf8 -ErrorAction Stop) {
        $number++
        $entry = $line.Trim()
        if (!$entry -or $entry.StartsWith('#')) { continue }
        if ($entry -notmatch '^((?:OPEN_AUTH_)[A-Z][A-Z0-9_]*)=(.*)$') {
            throw "Invalid development environment entry at line $number."
        }
        $name = $Matches[1]
        $rawValue = $Matches[2].Trim()
        if ($values.Contains($name)) { throw "Duplicate environment variable $name at line $number." }
        if ($rawValue -match "^'((?:[^']|\\')*)'$") {
            $value = $Matches[1].Replace("\'", "'")
        } elseif ($rawValue -match '^[A-Za-z0-9_./:@?&=+%,-]*$') {
            $value = $rawValue
        } else {
            throw "Use a single-quoted literal for $name at line $number."
        }
        $values[$name] = $value
    }
    return $values
}

function New-DevelopmentEnv {
    param([Parameter(Mandatory)][string]$Path)

    if (Test-Path -LiteralPath $Path) { return }

    $rsa = [Security.Cryptography.RSA]::Create(3072)
    try {
        $signingRing = @{
            v = 1
            active_kid = 'development'
            keys = @{
                development = @{
                    expires_at = [DateTime]::UtcNow.AddYears(2).ToString('o')
                    pkcs8 = [Convert]::ToBase64String($rsa.ExportPkcs8PrivateKey())
                }
            }
        } | ConvertTo-Json -Depth 4 -Compress
    } finally {
        $rsa.Dispose()
    }
    $fingerprintRing = @{
        v = 1
        active_version = 1
        keys = @{ '1' = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32)) }
    } | ConvertTo-Json -Depth 3 -Compress
    $secrets = @{
        OPEN_AUTH_ADMIN_PASSWORD = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(24))
        OPEN_AUTH_PLATFORM_SECRET = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
        OPEN_AUTH_SIGNING_KEYRING = $signingRing
        OPEN_AUTH_FINGERPRINT_KEYRING = $fingerprintRing
        OPEN_AUTH_ENVELOPE_KEY = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
    }
    $template = Get-Content -LiteralPath (Join-Path $script:ProjectRoot '.env.example') -Raw -Encoding utf8
    foreach ($name in $secrets.Keys) {
        $template = $template.Replace("$name=''", "$name='$($secrets[$name])'")
    }
    $file = [IO.File]::Open($Path, [IO.FileMode]::CreateNew)
    try {
        $writer = [IO.StreamWriter]::new($file)
        try { $writer.Write($template) } finally { $writer.Dispose() }
    } finally {
        $file.Dispose()
    }
    Write-Output "Created local configuration at $Path"
}

function Invoke-WithDevelopmentEnvironment {
    param(
        [Parameter(Mandatory)][string]$Path,
        [Parameter(Mandatory)][scriptblock]$Action
    )

    $settings = Read-DevelopmentEnv $Path
    foreach ($name in 'OPEN_AUTH_MYSQL_PORT', 'OPEN_AUTH_MONGO_PORT', 'OPEN_AUTH_SMTP_PORT', 'OPEN_AUTH_MAIL_UI_PORT') {
        $port = 0
        if (![int]::TryParse($settings[$name], [ref]$port) -or $port -lt 1 -or $port -gt 65535) {
            throw "$name must be a TCP port between 1 and 65535."
        }
    }
    foreach ($name in 'OPEN_AUTH_DEV_MYSQL_ROOT_PASSWORD', 'OPEN_AUTH_DEV_MONGO_ROOT_PASSWORD') {
        if (!$settings[$name]) { throw "$name is required." }
    }
    $database = $settings['OPEN_AUTH_DEV_DATABASE']
    if ($database -cnotmatch '^[a-z][a-z0-9_]{0,62}$' -or $database -in 'mysql', 'sys', 'information_schema', 'performance_schema') {
        throw 'OPEN_AUTH_DEV_DATABASE must name a local application database.'
    }
    if (!$settings['OPEN_AUTH_MONGO_DATABASE']) {
        $settings['OPEN_AUTH_MONGO_DATABASE'] = if ($database -ceq 'open_auth_development') { 'open_auth' } else { $database }
    }
    $mongoDatabase = $settings['OPEN_AUTH_MONGO_DATABASE']
    if ($mongoDatabase -cnotmatch '^[a-z0-9_-]{1,63}$' -or $mongoDatabase -in 'admin', 'local', 'config') {
        throw 'OPEN_AUTH_MONGO_DATABASE must name a local avatar database.'
    }
    if ($database -cne 'open_auth_development' -and $mongoDatabase -ceq 'open_auth') {
        throw 'Use an isolated MongoDB database for a non-default local MySQL database.'
    }
    if (!$settings['OPEN_AUTH_MYSQL_DSN']) {
        $settings['OPEN_AUTH_MYSQL_DSN'] = "root:$($settings['OPEN_AUTH_DEV_MYSQL_ROOT_PASSWORD'])@tcp(127.0.0.1:$($settings['OPEN_AUTH_MYSQL_PORT']))/$database"
    }
    if ($settings['OPEN_AUTH_MYSQL_DSN'] -cnotmatch '@tcp\((?:127\.0\.0\.1|localhost|\[::1\]):[0-9]+\)/(?<database>[a-z][a-z0-9_]*)(?:\?.*)?$' -or $Matches['database'] -cne $database) {
        throw 'OPEN_AUTH_MYSQL_DSN must use local TCP and the OPEN_AUTH_DEV_DATABASE name.'
    }
    if (!$settings['OPEN_AUTH_MONGO_URI']) {
        $password = [Uri]::EscapeDataString($settings['OPEN_AUTH_DEV_MONGO_ROOT_PASSWORD'])
        $settings['OPEN_AUTH_MONGO_URI'] = "mongodb://openauth:$password@127.0.0.1:$($settings['OPEN_AUTH_MONGO_PORT'])/?authSource=admin"
    }
    if (!$settings['OPEN_AUTH_SMTP_ENDPOINT']) {
        $settings['OPEN_AUTH_SMTP_ENDPOINT'] = "127.0.0.1:$($settings['OPEN_AUTH_SMTP_PORT'])"
    }

    $previous = @{}
    foreach ($entry in Get-ChildItem Env: | Where-Object { $_.Name -like 'OPEN_AUTH_*' }) {
        $previous[$entry.Name] = $entry.Value
    }
    try {
        foreach ($name in $previous.Keys) {
            [Environment]::SetEnvironmentVariable($name, $null, 'Process')
        }
        foreach ($name in $settings.Keys) {
            [Environment]::SetEnvironmentVariable($name, $settings[$name], 'Process')
        }
        & $Action $settings
    } finally {
        foreach ($name in $settings.Keys) {
            [Environment]::SetEnvironmentVariable($name, $null, 'Process')
        }
        foreach ($name in $previous.Keys) {
            [Environment]::SetEnvironmentVariable($name, $previous[$name], 'Process')
        }
    }
}

function Get-DevelopmentComposeArgs {
    param([Parameter(Mandatory)][string]$EnvFile)

    return @('compose', '--project-directory', $script:ProjectRoot, '--env-file', $EnvFile,
        '-f', (Join-Path $script:ProjectRoot 'compose.dev.yaml'))
}

Export-ModuleMember -Function Get-DevelopmentEnvPath, New-DevelopmentEnv, Invoke-WithDevelopmentEnvironment, Get-DevelopmentComposeArgs
