param(
    [ValidateRange(1, 65535)]
    [int]$Port = 8787
)

$ErrorActionPreference = 'Stop'

# Keep UTF-8 output readable in Windows PowerShell 5.1 without modifying global settings.
try {
    [Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
} catch {
}

$exe = Join-Path $PSScriptRoot 'shiori-ai.exe'
if (-not (Test-Path -LiteralPath $exe)) {
    Write-Error "Missing executable: $exe"
    exit 1
}

# Never accept or pass password via environment variables in local masked prompt mode.
Remove-Item Env:APP_PASSWORD -ErrorAction SilentlyContinue

$env:APP_PORT = [string]$Port
$env:ALLOW_COMPATIBLE = '1'
$env:ALLOW_REMOTE = '1'
$env:ALLOW_LOCAL_SHORT_PASSWORD = '1'

Set-Location -LiteralPath $PSScriptRoot
& $exe -prompt-password -allow-local-short-password
exit $LASTEXITCODE
