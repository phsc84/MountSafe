# install-winfsp.ps1 - installs the WinFsp driver on a CI runner, which the
# tests on a real drive need. The version and the checksum are pinned: the
# checksum is the one GitHub shows for the release. Needs administrator
# rights; not for a PC, where the user runs the installer.
$ErrorActionPreference = "Stop"
$url = "https://github.com/winfsp/winfsp/releases/download/v2.2/winfsp-2.2.26323.msi"
$sha256 = "36CE01F9EEDBBE6842B7FB4BEDC79D7D4F71983E8ACEB6877B46A07B331C7E19"

$msi = Join-Path ([IO.Path]::GetTempPath()) "winfsp.msi"
Invoke-WebRequest -UseBasicParsing $url -OutFile $msi
$got = (Get-FileHash -Algorithm SHA256 $msi).Hash
if ($got -ne $sha256) { throw "the installer has the checksum $got instead of $sha256" }
$p = Start-Process msiexec.exe -ArgumentList "/i", "`"$msi`"", "/qn", "/norestart" -Wait -PassThru
if ($p.ExitCode -notin 0, 3010) { throw "the installer failed with $($p.ExitCode)" }
"WinFsp is installed"
