param([string]$Version = "0.1.0-local", [string]$PackageDir = ".\dist", [string]$InstallDir = "$env:LOCALAPPDATA\Programs\shendu")
$ErrorActionPreference = "Stop"
$arch = switch ($env:PROCESSOR_ARCHITECTURE) { "ARM64" { "arm64" } default { "amd64" } }
$archive = Join-Path $PackageDir "shendu_${Version}_windows_${arch}.zip"
if (!(Test-Path $archive)) { throw "missing package: $archive" }
$checksumFile = Join-Path $PackageDir "checksums.txt"
if (!(Test-Path $checksumFile)) { throw "missing checksums: $checksumFile" }
$entry = Get-Content $checksumFile | Where-Object { $_ -match [regex]::Escape((Split-Path -Leaf $archive)) }
if (!$entry) { throw "checksum entry missing for $archive" }
$expected = ($entry -split '\s+')[0].ToLower()
$actual = (Get-FileHash $archive -Algorithm SHA256).Hash.ToLower()
if ($actual -ne $expected) { throw "checksum mismatch for $archive" }
$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("shendu-install-" + [guid]::NewGuid())
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
try {
  Expand-Archive -Path $archive -DestinationPath $tmp
  New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
  Copy-Item (Join-Path $tmp "shendu.exe") (Join-Path $InstallDir "shendu.exe") -Force
  Write-Host "installed $InstallDir\shendu.exe"
} finally { Remove-Item -Recurse -Force $tmp }
