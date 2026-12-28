# gui-smoke.ps1 - builds MountSafe.exe from this checkout and drives its
# window with scripts\gui-test\Smoke-Open.ps1. Needs WinFsp and an interactive
# desktop (UI Automation).
#
#   .\scripts\ci\gui-smoke.ps1 -Work C:\...\gui-smoke
#
# The binary counts the coverage of the window (internal\gui, cmd) and leaves
# it in $Work\gui.cover, for SPEC-quality section 7. Exit code 0 when every
# step succeeded; screenshots are in $Work\open\shots.
param([Parameter(Mandatory)][string]$Work)
$ErrorActionPreference = "Stop"
$repo = Resolve-Path (Join-Path $PSScriptRoot "..\..")

if (Test-Path $Work) { Remove-Item -Recurse -Force $Work }
New-Item -ItemType Directory -Force $Work, (Join-Path $Work "cover") | Out-Null
$Work = (Resolve-Path $Work).Path
$exe = Join-Path $Work "MountSafe.exe"
Push-Location $repo
try {
  # The manifest in the resources selects Common Controls 6, which the
  # window needs; they are generated, as by build-dev.ps1.
  Remove-Item cmd\mountsafe\*.syso
  go tool winres make "-version=$(go tool winres version -release)" -o cmd/mountsafe/rsrc_windows_amd64.syso
  if ($LASTEXITCODE -ne 0) { throw "winres failed" }
  go build -trimpath -cover "-coverpkg=./internal/gui,./cmd/..." -ldflags="-H=windowsgui" -o $exe ./cmd/mountsafe
  if ($LASTEXITCODE -ne 0) { throw "go build failed" }
  $env:GOCOVERDIR = Join-Path $Work "cover"
  & powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts\gui-test\Smoke-Open.ps1 -Exe $exe -Work (Join-Path $Work "open")
  $code = $LASTEXITCODE
  go tool covdata textfmt "-i=$env:GOCOVERDIR" "-o=$(Join-Path $Work 'gui.cover')"
  if ($LASTEXITCODE -ne 0) { throw "the coverage can't be read" }
} finally { Pop-Location }
exit $code
