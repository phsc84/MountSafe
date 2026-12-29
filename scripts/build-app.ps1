# What build-common.ps1, build-dev.ps1 and build-release.ps1 need to know
# about MountSafe. Those three are the same as in RestoreSafe, TidySafe and
# DeskSafe.

$AppName = 'MountSafe'
$ExeName = 'MountSafe.exe'
$ResourceDir = 'cmd\mountsafe'
$ZipFiles = @() # beside the program and its licences

# -H=windowsgui: a window application; no console window opens.
function Invoke-AppBuild([string]$Version, [string]$Dir) {
    Invoke-GoBuild './cmd/mountsafe' "$Dir\$ExeName" "-H=windowsgui -X github.com/phsc84/mountsafe/internal/restoresafe/buildinfo.Version=$Version"
}

# THIRD_PARTY_LICENSES has the notice of WinFsp, which isn't in the program.
function Copy-AppLicenses([string]$Dir) { }
