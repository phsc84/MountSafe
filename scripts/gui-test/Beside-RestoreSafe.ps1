# Beside-RestoreSafe.ps1 - runs a released RestoreSafe.exe while MountSafe has
# one of its backups open (spec 6.1): the new backup is made, the cleanup
# leaves the open backup whole, the drive goes on working, and the cleanup
# after "Close backup" deletes it.
#
#   .\Beside-RestoreSafe.ps1 -Exe ..\..\sandbox\MountSafe.exe -RestoreSafe C:\...\RestoreSafe.exe -Work C:\...\work
#
# Both programs run as copies in Work, which is made anew. Exit code 0 when
# every step succeeded. Needs WinFsp and a desktop.
param(
  [Parameter(Mandatory)][string]$Exe,
  [Parameter(Mandatory)][string]$RestoreSafe,
  [Parameter(Mandatory)][string]$Work
)
. "$PSScriptRoot\GuiDriver.ps1"
$Ids += @{ Open = 206; Show = 301; Close = 302; OpenTitle = 304 } # MountSafe's (Smoke-Open.ps1)
$Password = "correct horse battery"

if (Test-Path $Work) { Remove-Item -Recurse -Force $Work }
New-Item -ItemType Directory -Force "$Work\rs", "$Work\ms", "$Work\src\Docs", "$Work\backups", "$Work\shots" | Out-Null
$Work = (Resolve-Path $Work).Path
Copy-Item $RestoreSafe "$Work\rs\RestoreSafe.exe"
Copy-Item $Exe "$Work\ms\MountSafe.exe"
[IO.File]::WriteAllText("$Work\src\Docs\notes.txt", "version 1")
$w = $Work -replace '\\', '/'
$config = @"
source_directories:
  - "$w/src/Docs"
backup_directory: "$w/backups"
split_size_mb: 1
retention_keep: 2
differential:
  enabled: false
  full_backup_interval_days: 30
  max_size_percent: 50
  retention_keep_differentials: 0
exclude: []
on_unreadable_file: "fail"
log_level: "info"
verify_after_backup: true
reminder_days: 7
authentication_mode: 1
recovery_code: false
password_min_length: 12
argon2:
  time: 2
  memory_mb: 64
  threads: 1
"@
foreach ($d in "rs", "ms") { [IO.File]::WriteAllText("$Work\$d\config.yaml", $config) }

$failures = 0
function Check([bool]$ok, [string]$what) { if ($ok) { "ok: $what" | Out-Host } else { "FAILED: $what" | Out-Host; $script:failures++ } }
function Sets { @(Get-ChildItem "$Work\backups\*-001.enc" | ForEach-Object { $_.Name }) }

# Backup makes a backup with RestoreSafe and returns the title of its result.
function Backup([string]$name) {
  Click-Control $rsMain HeroPrimary 60
  $plan = Wait-Until { Find-Window $rs.Id "RestoreSafePlan" } 20 "the plan"
  Wait-Until { Find-Control $plan PlanStart -Enabled } 60 "the plan's Start" | Out-Null
  Click-Control $plan PlanStart
  $end = (Get-Date).AddSeconds(60)
  while (-not (Find-Control $rsMain RunDone -Enabled)) {
    if ((Get-Date) -gt $end) { throw "timeout waiting for the backup" }
    $dlg = Find-Window $rs.Id "RestoreSafeInputDialog"
    if ($dlg) {
      $n = @([U]::Children($dlg) | Where-Object { [U]::Class($_) -eq "Edit" }).Count
      Fill-Dialog $dlg @(@($Password) * $n)
    }
    Start-Sleep -Milliseconds 500
  }
  $title = Text-Of $rsMain RunTitle
  Shot $rsMain "$Work\shots\$name.png"
  Click-Control $rsMain RunDone
  return $title
}

$rs = $ms = $rsMain = $msMain = $null
try {
  $rs = Start-Process "$Work\rs\RestoreSafe.exe" -PassThru
  $rsMain = Wait-Until { Find-Window $rs.Id "RestoreSafeMainWindow" } 20 "RestoreSafe"
  "first backup: $(Backup 'backup-1')"
  $first = @(Sets)
  Check ($first.Count -eq 1) "RestoreSafe made a backup"

  $ms = Start-Process "$Work\ms\MountSafe.exe" -PassThru
  $msMain = Wait-Until { Find-Window $ms.Id "MountSafeMainWindow" } 20 "MountSafe"
  Click-Control $msMain Open
  Fill-Dialog (Wait-Until { Find-Window $ms.Id "MountSafeInputDialog" } 20 "the password dialog") @($Password)
  Wait-Until { Find-Control $msMain Show -Enabled } 60 "the open backup" | Out-Null
  $letter = [regex]::Match((Text-Of $msMain OpenTitle), '[A-Z]:').Value
  Check ([IO.File]::ReadAllText("$letter\Docs\notes.txt") -eq "version 1") "MountSafe shows it"
  Start-Sleep -Milliseconds 1500
  foreach ($x in @((New-Object -ComObject Shell.Application).Windows())) { try { if ($x.Document.Folder.Self.Path -like "$letter*") { $x.Quit() } } catch { } }

  # The third backup makes the first one superfluous (retention_keep: 2, the
  # smallest RestoreSafe accepts), so its cleanup tries to delete it.
  [IO.File]::WriteAllText("$Work\src\Docs\notes.txt", "version 2")
  "second backup: $(Backup 'backup-2')"
  [IO.File]::WriteAllText("$Work\src\Docs\notes.txt", "version 3")
  "third backup, whose cleanup wants the open one: $(Backup 'backup-3-beside')"
  $now = @(Sets)
  $tried = @(Get-ChildItem "$Work\backups\*.log" | Select-String "WARN").Count -gt 0
  Check $tried "the cleanup tried to delete the open backup"
  Check ($now.Count -eq 3 -and $now -contains $first[0]) "the new backup is there, and the open one is still whole"
  Check ([IO.File]::ReadAllText("$letter\Docs\notes.txt") -eq "version 1") "the drive still shows the first"

  Click-Control $msMain Close
  Wait-Until { -not [IO.Directory]::Exists("$letter\") } 20 "the drive to disappear" | Out-Null
  [IO.File]::WriteAllText("$Work\src\Docs\notes.txt", "version 4")
  "backup after closing: $(Backup 'backup-4')"
  $now = @(Sets)
  Check ($now.Count -eq 2 -and $now -notcontains $first[0]) "the next cleanup deletes it"
} catch {
  "FAILED: $_ ($($_.InvocationInfo.ScriptLineNumber))"; $failures++
} finally {
  if ($ms) { Close-App $ms $msMain }
  if ($rs) { Close-App $rs $rsMain }
}
Get-ChildItem "$Work\backups" -Filter *.log | ForEach-Object { Get-Content $_.FullName | Select-String "WARN|ERROR" }
if ($failures) { "$failures steps failed"; exit 1 }
"every step succeeded"
exit 0
