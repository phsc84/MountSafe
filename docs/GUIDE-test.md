# Guide: manual test

| | |
|---|---|
| Status | Living |
| Covers | What only a person, real programs or real hardware can check. Everything else is tested automatically |

Build with `.\scripts\build-dev.ps1`; the program is `sandbox\MountSafe.exe`. MountSafe can't change a backup, so your real backups may be used. Write down what differs, with the number.

## 1. Opening

| No. | Do | Expect |
|---|---|---|
| 1 | Copy `MountSafe.exe` into the folder of RestoreSafe's `config.yaml` and start it | It lists your backups, newest first, with the same folders and dates as RestoreSafe |
| 2 | Start it from a folder without a `config.yaml` | It asks for the backup directory; **Browse…** finds it and the list appears |
| 3 | Open the newest backup with the password | Explorer opens the drive after a few seconds. Each backed-up folder is a folder on it |
| 4 | Open a backup with the YubiKey, if you use one | The same questions as in RestoreSafe; the drive appears |
| 5 | Open an older backup with the recovery code | The drive appears |
| 6 | Read the texts of the window once | Clear, nothing cut off |

## 2. Using the drive

| No. | Do | Expect |
|---|---|---|
| 7 | Browse folders with many files; sort by date; look at the properties of a file | Quick; names, sizes and dates as in the original |
| 8 | A folder with photos, large icons | The previews appear |
| 9 | Open a Word or Excel file | It opens as read-only |
| 10 | Open a PDF, a photo, and a video; jump around in the video | They open; the video goes on at the new place |
| 11 | Copy a large folder (some GB) to your PC | It is copied without an error; the speed is acceptable |
| 12 | Try to delete, rename and save a file on the drive | Windows refuses each |
| 13 | Open a file whose old version you know (changed since the backup) | The old version |

## 3. Closing

| No. | Do | Expect |
|---|---|---|
| 14 | **Close backup** with a Word file of the drive open | It names the file and asks. **Keep it open** keeps the drive, **Close anyway** removes it |
| 15 | Close the window while a backup is open | The drive disappears, and the program ends |

## 4. Hardware and other programs

| No. | Do | Expect |
|---|---|---|
| 16 | A backup on the NAS: open it, look at files, copy some | Works; slower than a local drive |
| 17 | Disconnect the network while the backup of the NAS is open, open a file, then reconnect | An error for the file, also listed in the window. After reconnecting, files open again without opening the backup anew |
| 18 | The same with a USB drive, if you have backups on one: pull it out and plug it in again | As 17 |
| 19 | Let the PC sleep while a backup is open, and wake it | The drive still works |
| 20 | Make a backup with RestoreSafe while MountSafe has an older one open | The backup succeeds. If cleanup wanted to delete the open one, RestoreSafe warns |
| 21 | Move the window to a screen with another scaling, if you have one | Sharp, nothing cut off |

## 5. The lists

| No. | Do | Expect |
|---|---|---|
| 22 | Drag the bar between **Backups** and **Folders to open** up and down | The lists change their heights without flickering; each keeps at least three rows |
| 23 | **Deselect all**, then tick one folder and open the backup | Only this folder is on the drive |
| 24 | **Select all** | All folders are ticked again |
| 25 | Open a backup on the NAS with all folders | A bar moves the whole time, and the line above it says what is going on. With the file lists, the bar fills up |
