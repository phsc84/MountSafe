# Guide: development (Windows)

| | |
|---|---|
| Status | Living |
| Covers | Setting up a machine, the icon, building, testing by hand |

## 1. Set up a machine

You need Windows 10 or 11 (64-bit), Go, Git, and the driver WinFsp 2.2 or newer:

```powershell
winget install --id GoLang.Go -e
winget install --id Git.Git -e
```

WinFsp: run the installer from [its page](https://winfsp.dev/rel/); the part "Core" is enough. Then, in the project folder:

```powershell
go tool ci fast
.\scripts\build-dev.ps1
```

The developer tools are pinned in `go.mod`; there is nothing else to install.

## 2. The code

| Folder | Holds |
|---|---|
| `internal/restoresafe` | the copy of RestoreSafe's code; never edit it ([tools/sync](../tools/sync/README.md)) |
| `internal/blocks` | reading any place of an encrypted section, the part files, the cache |
| `internal/view` | the folders and files of a backup, checksums |
| `internal/winfsp` | the connection to the driver |
| `internal/opening` | the list of backups; opening one with its keys |
| `internal/screen` | what the window shows, as plain Go without a window |
| `internal/gui` | the window; `rs_*.go` are copied files |
| `cmd/mountsafe` | the program |

The rules between them are in the documentation of `internal/architecture`, and its tests enforce them.

## 3. Create the icon

The sources are in `assets\icon\`. Draw changes in `MountSafe_light.svg` and `MountSafe_dark.svg`, and export each as a PNG of 1536 × 1536 pixels named `..._1536px.png`. The other sizes and the `.ico` are made from it:

```powershell
go run ./tools/icon assets/icon/MountSafe_light_1536px.png
```

## 4. Build

`.\scripts\build-dev.ps1` writes `sandbox\MountSafe.exe`. `.\scripts\build-release.ps1` builds the ZIP of a release from `main` into `dist\`. Both are the same scripts as in RestoreSafe, whose [guide](https://github.com/phsc84/RestoreSafe/blob/main/docs/GUIDE-development.md) explains them.

## 5. Test the window

Take your hands off mouse and keyboard while a script runs.

```powershell
.\scripts\gui-test\Smoke-Open.ps1 -Exe sandbox\MountSafe.exe -Work sandbox\gui
.\scripts\gui-test\Beside-RestoreSafe.ps1 -Exe sandbox\MountSafe.exe -RestoreSafe C:\...\RestoreSafe.exe -Work sandbox\beside
```

The second one runs a released RestoreSafe beside MountSafe. CI doesn't run it; run it before a release and after `sync`.

The driver under load, 20 programs reading at once for 10 minutes: set `$env:MOUNTSAFE_STRESS = "10m"` and run `go test -count=1 -timeout 15m -run TestManyReaders ./internal/winfsp`.
