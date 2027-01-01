# Smoke-Open.ps1 - drives the real MountSafe window: opens a backup with a
# wrong and then the right password, compares the drive with what RestoreSafe
# restored, tries to write, closes with a file open, cancels an opening, and
# opens only some folders.
#
#   .\Smoke-Open.ps1 -Exe ..\..\sandbox\MountSafe.exe -Work C:\...\work
#
# Work is made anew: it gets a copy of the program with a config.yaml, and
# test backups (TestWriteBackups in internal\opening). Screenshots are in
# Work\shots. Exit code 0 when every step succeeded. Needs WinFsp and a
# desktop.
param(
  [Parameter(Mandatory)][string]$Exe,
  [Parameter(Mandatory)][string]$Work
)
. "$PSScriptRoot\GuiDriver.ps1"

# The control IDs of MountSafe (choosepage.go, openpage.go); TestControlIDs
# in internal\gui compares them.
$Ids = [ordered]@{
  Browse    = 201
  Refresh   = 202
  Runs      = 203
  Folders   = 204
  Letter    = 205
  Open      = 206
  Cancel    = 207
  Download  = 208
  About     = 209
  Status    = 210
  All       = 211
  None      = 212
  Split     = 213
  Progress  = 214
  Show      = 301
  Close     = 302
  Files     = 303
  OpenTitle = 304
}
$Password = "a password for tests"

$repo = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
if (Test-Path $Work) { Remove-Item -Recurse -Force $Work }
New-Item -ItemType Directory -Force "$Work\shots" | Out-Null
$Work = (Resolve-Path $Work).Path
Copy-Item $Exe "$Work\MountSafe.exe"
Push-Location $repo
try {
  $env:MOUNTSAFE_WRITE_BACKUPS = $Work
  go test -count=1 -run '^TestWriteBackups$' ./internal/opening | Out-Host
  if ($LASTEXITCODE -ne 0) { throw "the test backups couldn't be written" }
} finally {
  Remove-Item Env:MOUNTSAFE_WRITE_BACKUPS
  Pop-Location
}
$dir = "$Work\backups" -replace '\\', '/'
[IO.File]::WriteAllText("$Work\config.yaml", "source_directories:`n  - `"$dir`"`nbackup_directory: `"$dir`"`n")

$shot = 0
function Snap($hwnd, [string]$name) {
  $script:shot++
  Start-Sleep -Milliseconds 200
  Shot $hwnd (Join-Path "$Work\shots" ("{0:D2}-{1}.png" -f $script:shot, $name))
  foreach ($o in Test-Overlaps $hwnd $name) { Fail $o }
}
$failures = 0
function Fail([string]$what) { "FAILED: $what" | Out-Host; $script:failures++ }
function Check([bool]$ok, [string]$what) { if ($ok) { "ok: $what" | Out-Host } else { Fail $what } }
# Select-Row selects a row and looks whether it is: about one accSelect in ten
# does nothing, without an error. The keyboard and the mouse always work.
function Select-Row($list, [int]$index) {
  Wait-Until {
    Select-ListItem $list $index
    [int][U]::SendMessage($list, 0x100C, [IntPtr]-1, [IntPtr]2) -eq $index  # LVM_GETNEXTITEM, LVNI_SELECTED
  } 10 "row $index to be selected" | Out-Null
}
function Height-Of([string]$name) {
  $r = New-Object U+RECT; [U]::GetWindowRect((Find-Control $main $name), [ref]$r) | Out-Null
  $r.B - $r.T
}
# Drag-Split drags the bar between the lists by $y pixels; the messages of the
# mouse are relative to the bar, which moves along. They are posted together:
# in a pause between them, Windows reports where the real mouse is.
Add-Type -Namespace Smoke -Name Mouse -MemberDefinition @'
[DllImport("user32.dll")] static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
public static void Drag(IntPtr h, int y) {
  PostMessage(h, 0x0201, (IntPtr)1, (IntPtr)(2 << 16));
  PostMessage(h, 0x0200, (IntPtr)1, (IntPtr)((2 + y) << 16));
  PostMessage(h, 0x0202, IntPtr.Zero, (IntPtr)(2 << 16));
}
'@
function Drag-Split([int]$y) {
  [Smoke.Mouse]::Drag((Find-Control $main Split), $y)
  Start-Sleep -Milliseconds 300
}
function Dialog { Find-Window $p.Id "MountSafeInputDialog" }

# Open-Backup clicks Open and gives the passwords in turn.
function Open-Backup([string[]]$passwords) {
  Click-Control $main Open
  foreach ($pw in $passwords) {
    $dlg = Wait-Until { Dialog } 30 "the password dialog"
    Fill-Dialog $dlg @($pw)
    Wait-Until { (Dialog) -ne $dlg } 10 "the dialog to close" | Out-Null
  }
  Wait-Until { Find-Control $main Show -Enabled } 60 "the open backup" | Out-Null
  $letter = [regex]::Match((Text-Of $main OpenTitle), '[A-Z]:').Value
  if (-not $letter) { throw "the title names no drive: $(Text-Of $main OpenTitle)" }
  return $letter
}
# Close-Explorer closes the Explorer windows that show the drive: MountSafe
# opens one.
function Close-Explorer([string]$letter) {
  Start-Sleep -Milliseconds 1500
  foreach ($w in @((New-Object -ComObject Shell.Application).Windows())) {
    try { if ($w.Document.Folder.Self.Path -like "$letter*") { $w.Quit() } } catch { }
  }
}
function Wait-Gone([string]$letter) {
  Wait-Until { -not [IO.Directory]::Exists("$letter\") } 20 "the drive to disappear" | Out-Null
  Wait-Until { Find-Control $main Open -Enabled } 20 "the list of backups" | Out-Null
}

$main = $null
$p = Start-Process "$Work\MountSafe.exe" -PassThru
try {
  $main = Wait-Until { Find-Window $p.Id "MountSafeMainWindow" } 20 "the window"
  Wait-Until { Find-Control $main Open -Enabled } 20 "the list of backups" | Out-Null
  Snap $main "choose"
  $runs = @(Get-ListRows (Find-Control $main Runs))
  Check ($runs.Count -eq 3) "three backups are listed: $($runs -join ' | ')"
  Click-Control $main About
  $about = Wait-Until { Find-Window $p.Id "#32770" } 10 "About"
  Snap $about "about"
  Click-TaskButton $p.Id "OK"
  # Until it is gone, the main window is disabled.
  Wait-Until { -not (Find-Window $p.Id "#32770") } 10 "About to close" | Out-Null

  # The bar between the lists. Where it stops, both lists keep three rows.
  $runsHigh = Height-Of Runs; $foldersHigh = Height-Of Folders
  Drag-Split 40
  Check ((Height-Of Runs) -gt $runsHigh -and (Height-Of Runs) + (Height-Of Folders) -eq $runsHigh + $foldersHigh) "the bar makes the list of backups higher and that of folders lower"
  Snap $main "dragged"
  Drag-Split 5000
  $least = Height-Of Folders
  Drag-Split -5000
  Check ($least -gt 50 -and [Math]::Abs((Height-Of Runs) - $least) -le 2) "the bar leaves both lists some rows ($least pixels)"
  Drag-Split ($runsHigh - (Height-Of Runs))

  # All folders at once.
  Click-Control $main None
  Check (-not (Find-Control $main Open -Enabled) -and (Text-Of $main Status) -like "Tick at least*") "Deselect all leaves nothing to open"
  Snap $main "none"
  Click-Control $main All
  Check ([bool](Find-Control $main Open -Enabled) -and -not (Text-Of $main Status).Trim()) "Select all ticks them again"

  # The differential, with a wrong password first.
  $list = Find-Control $main Runs
  $diff = 0; while ($runs[$diff] -notlike "*Documents*") { $diff++ }
  Select-Row $list $diff
  Check (@(Get-ListRows (Find-Control $main Folders))[0] -like "*Differential*") "the newest backup of Documents is the differential"
  Click-Control $main Open
  $dlg = Wait-Until { Dialog } 30 "the password dialog"
  Snap $dlg "password"
  Check ([bool](Find-Control $main Progress)) "a bar shows the progress of the opening"
  Snap $main "opening"
  Fill-Dialog $dlg @("wrong password")
  $dlg = Wait-Until { $d = Dialog; if ($d -and $d -ne $dlg) { $d } } 30 "the second question"
  Snap $dlg "wrong-password"
  Fill-Dialog $dlg @($Password)
  Wait-Until { Find-Control $main Show -Enabled } 60 "the open backup" | Out-Null
  $letter = [regex]::Match((Text-Of $main OpenTitle), '[A-Z]:').Value
  Close-Explorer $letter
  Snap $main "open"
  $notes = @(Get-ListRows (Find-Control $main Files))
  Check ($notes.Count -eq 2 -and "$notes" -like "*locked and new.db*" -and "$notes" -like "*busy.db*") "the skipped and the older file are listed"

  # The same as the restored folder, read as any program does.
  robocopy "$letter\Documents" "$Work\copied" /E /COPY:DAT /DCOPY:DAT /R:0 /W:0 /NP /NFL /NDL /NJH /NJS | Out-Null
  Check ($LASTEXITCODE -lt 8) "robocopy copies the drive"
  $hashes = foreach ($d in "restored", "copied") {
    # \\?\ for the long path among the files
    $root = "\\?\$Work\$d"
    ([IO.Directory]::GetFiles($root, "*", "AllDirectories") | Sort-Object | ForEach-Object {
      $s = [IO.File]::OpenRead($_); $h = [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($s)); $s.Close()
      $_.Substring($root.Length) + " " + $h }) -join "`n"
  }
  Check ($hashes[0] -and $hashes[0] -eq $hashes[1]) "the copy is the same as a restore ($(($hashes[0] -split "`n").Count) files)"

  foreach ($write in { [IO.File]::WriteAllText("$letter\new.txt", "x") }, { [IO.File]::Delete("$letter\Documents\changed.txt") },
    { [IO.Directory]::CreateDirectory("$letter\Documents\made now") }, { [IO.File]::Move("$letter\Documents\changed.txt", "$letter\Documents\other.txt") }) {
    $refused = $false
    try { & $write } catch { $refused = $true }
    Check $refused "Windows refuses:$write"
  }

  # Closing while a file is open asks first.
  $f = [IO.File]::OpenRead("$letter\Documents\changed.txt")
  Click-Control $main Close
  $ask = Wait-Until { Find-Window $p.Id "#32770" } 10 "the question before closing"
  Snap $ask "question"
  Click-TaskButton $p.Id "Keep it open"
  Start-Sleep -Milliseconds 500
  Check ([IO.File]::Exists("$letter\Documents\changed.txt")) "Keep it open keeps the drive"
  $f.Close()
  Start-Sleep -Milliseconds 300
  Click-Control $main Close
  Wait-Gone $letter
  Check $true "Close backup removes the drive"

  # Cancel at the password.
  Click-Control $main Open
  $dlg = Wait-Until { Dialog } 30 "the password dialog"
  [U]::PostMessage($dlg, 0x0111, [IntPtr]470, [IntPtr]::Zero) | Out-Null
  Wait-Until { -not (Dialog) -and (Find-Control $main Open -Enabled) } 20 "the end of the opening" | Out-Null
  # The window hides the bar a moment after it enables Open.
  $gone = $false
  try { $gone = Wait-Until { -not (Find-Control $main Progress) } 5 "the bar to go" } catch { }
  Check $gone "Cancel ends the opening, and the bar is gone"

  # The other folder; the window is closed while the backup is open.
  $other = 0; while (@(Get-ListRows $list)[$other] -notlike "*Pictures*") { $other++ }
  Select-Row $list $other
  $letter = Open-Backup @($Password)
  Close-Explorer $letter
  Check ([IO.File]::Exists("$letter\Pictures\photo.bin") -and -not [IO.Directory]::Exists("$letter\Documents")) "only the chosen backup is on the drive"
  Snap $main "open-without-notes"
  [U]::PostMessage($main, 0x0010, [IntPtr]::Zero, [IntPtr]::Zero) | Out-Null
  Check ($p.WaitForExit(20000)) "closing the window ends the program"
  Check (-not [IO.Directory]::Exists("$letter\")) "and removes the drive"
} catch {
  Fail "$_ ($($_.InvocationInfo.ScriptLineNumber))"
  if ($main) { Shot $main "$Work\shots\failed.png" }
} finally {
  if (-not $p.HasExited) { Close-App $p $main }
}
if ($failures) { "$failures steps failed"; exit 1 }
"every step succeeded"
exit 0
