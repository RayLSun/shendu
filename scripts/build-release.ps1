param([string]$Version = "0.1.0-local")
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
$Dist = Join-Path $Root "dist"
Push-Location $Root
try {
  pnpm --dir web install --frozen-lockfile
  pnpm --dir web build
  New-Item -ItemType Directory -Force -Path $Dist | Out-Null
  $targets = @("windows/amd64", "windows/arm64")
  foreach ($target in $targets) {
    $parts = $target.Split("/")
    $goos = $parts[0]; $goarch = $parts[1]
    $name = "shendu_${Version}_${goos}_${goarch}"
    $stage = Join-Path $Dist $name
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $stage
    New-Item -ItemType Directory -Force -Path $stage | Out-Null
    $env:CGO_ENABLED = "0"; $env:GOOS = $goos; $env:GOARCH = $goarch
    go build -trimpath -o (Join-Path $stage "shendu.exe") ./cmd/shendu
    Copy-Item README.md $stage
    if (Test-Path "LICENSE") { Copy-Item LICENSE $stage }
    "This archive is a local build artifact. It is not evidence of a public release.`nRun shendu version, then shendu init --auto --dry-run --json before initialization." | Set-Content (Join-Path $stage "INSTALL.txt")
    $zip = Join-Path $Dist "$name.zip"
    Compress-Archive -Path (Join-Path $stage "*") -DestinationPath $zip -Force
    Remove-Item -Recurse -Force $stage
  }
  Get-ChildItem $Dist -Filter "shendu_${Version}_*.zip" | ForEach-Object {
    $hash = (Get-FileHash $_.FullName -Algorithm SHA256).Hash.ToLower()
    "$hash  $($_.Name)"
  } | Set-Content (Join-Path $Dist "checksums.txt")
  @(
    "version=$Version"
    "built_at=$([DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ'))"
    "targets=$($targets -join ' ')"
    "public_release=false"
  ) | Set-Content (Join-Path $Dist "VERSION.txt")
} finally {
  Remove-Item Env:CGO_ENABLED,Env:GOOS,Env:GOARCH -ErrorAction SilentlyContinue
  Pop-Location
}
