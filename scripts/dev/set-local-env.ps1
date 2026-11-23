# Dot-source in a PowerShell session that runs the local M0 backend.
$openAuthMySqlPort = if ($env:OPEN_AUTH_MYSQL_PORT) { $env:OPEN_AUTH_MYSQL_PORT } else { '13306' }
$openAuthMongoPort = if ($env:OPEN_AUTH_MONGO_PORT) { $env:OPEN_AUTH_MONGO_PORT } else { '27018' }
$openAuthSmtpPort = if ($env:OPEN_AUTH_SMTP_PORT) { $env:OPEN_AUTH_SMTP_PORT } else { '11025' }

if (-not $env:OPEN_AUTH_MYSQL_DSN) {
    $openAuthMySqlPassword = if ($env:OPEN_AUTH_DEV_MYSQL_ROOT_PASSWORD) { $env:OPEN_AUTH_DEV_MYSQL_ROOT_PASSWORD } else { 'open-auth-dev-only' }
    $env:OPEN_AUTH_MYSQL_DSN = "root:${openAuthMySqlPassword}@tcp(127.0.0.1:$openAuthMySqlPort)/open_auth"
    Remove-Variable openAuthMySqlPassword
}
if (-not $env:OPEN_AUTH_MONGO_URI) {
    $openAuthMongoPassword = if ($env:OPEN_AUTH_DEV_MONGO_ROOT_PASSWORD) { $env:OPEN_AUTH_DEV_MONGO_ROOT_PASSWORD } else { 'open-auth-dev-only' }
    $openAuthMongoPassword = [Uri]::EscapeDataString($openAuthMongoPassword)
    $env:OPEN_AUTH_MONGO_URI = "mongodb://openauth:${openAuthMongoPassword}@127.0.0.1:${openAuthMongoPort}/?authSource=admin"
    Remove-Variable openAuthMongoPassword
}
if (-not $env:OPEN_AUTH_SMTP_ENDPOINT) {
    $env:OPEN_AUTH_SMTP_ENDPOINT = "127.0.0.1:$openAuthSmtpPort"
}
if (-not $env:OPEN_AUTH_SIGNING_KEYRING) {
    $openAuthRSA = [Security.Cryptography.RSA]::Create(3072)
    try {
        $env:OPEN_AUTH_SIGNING_KEYRING = @{
            v = 1
            active_kid = 'local-m0'
            keys = @{
                'local-m0' = @{
                    expires_at = [DateTime]::UtcNow.AddDays(1).ToString('o')
                    pkcs8 = [Convert]::ToBase64String($openAuthRSA.ExportPkcs8PrivateKey())
                }
            }
        } | ConvertTo-Json -Depth 4 -Compress
    } finally {
        $openAuthRSA.Dispose()
        Remove-Variable openAuthRSA
    }
}
if (-not $env:OPEN_AUTH_FINGERPRINT_KEYRING) {
    $env:OPEN_AUTH_FINGERPRINT_KEYRING = @{
        v = 1
        active_version = 1
        keys = @{ '1' = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32)) }
    } | ConvertTo-Json -Depth 3 -Compress
}
if (-not $env:OPEN_AUTH_ENVELOPE_KEY) {
    $env:OPEN_AUTH_ENVELOPE_KEY = [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
}
Remove-Variable openAuthMySqlPort,openAuthMongoPort,openAuthSmtpPort
