param([string]$Binary = ".\bin\shendu.exe")
$ErrorActionPreference = "Stop"
if (!(Test-Path $Binary)) { throw "missing executable: $Binary" }
$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("shendu-smoke-" + [guid]::NewGuid())
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
try {
  $env:HOME = Join-Path $tmp "home"; New-Item -ItemType Directory -Force $env:HOME | Out-Null
  $env:XDG_CONFIG_HOME = Join-Path $tmp "xdg"; New-Item -ItemType Directory -Force $env:XDG_CONFIG_HOME | Out-Null
  $env:SHENDU_CONFIG_DIR = Join-Path $tmp "config"
  $env:SHENDU_DB = Join-Path $env:SHENDU_CONFIG_DIR "shendu.db"
  & $Binary version | Out-Null
  if ($LASTEXITCODE -ne 0) { throw "version failed" }
  & $Binary help | Out-Null
  if ($LASTEXITCODE -ne 0) { throw "help failed" }
  & $Binary init --help 2>&1 | Out-Null
  if ($LASTEXITCODE -ne 0) { throw "init --help failed" }
  $json = & $Binary init --auto --dry-run --json --url http://127.0.0.1:1 --no-start --cwd $tmp
  if ($LASTEXITCODE -ne 0) { throw "dry-run failed: $json" }
  $report = $json | ConvertFrom-Json
  if ($report.dry_run -ne $true) { throw "dry-run report missing" }
  Write-Host "clean-home smoke passed: $Binary"
} finally {
  Remove-Item -Recurse -Force $tmp
}
