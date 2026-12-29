# Specification: MountSafe

| | |
|---|---|
| Status | Living. The work on it is in [PLAN.md](PLAN.md) |
| Covers | MountSafe, a separate program that shows a RestoreSafe backup as a read-only drive in Windows Explorer |
| Builds on | RestoreSafe's [SPEC-core.md](https://github.com/phsc84/RestoreSafe/blob/main/docs/SPEC-core.md) (container format, keys, file list, lock), cited as "core spec" |

## 1. Purpose

MountSafe opens a backup without restoring it. The user picks a backup, unlocks it as in RestoreSafe, and browses it as a drive: look at an old version of a file, open it, or copy it out.

### 1.1 Goals

1. **Never changes anything.** MountSafe writes to no backup and to no source folder. A defect in it can't damage a backup.
2. **Correct content or an error.** A program never receives bytes that failed their check.
3. **No decrypted copy on disk made by MountSafe.** Section 7 says what other programs may still do.
4. **RestoreSafe doesn't change at all.** It doesn't know MountSafe, and MountSafe adapts to it (section 8).

### 1.2 Not supported

- **Adding, changing or deleting files in a backup.** Permanently out of scope (owner, 2026-12-28). An added file would be missing from the next backup, whose content is the source folder, and cleanup would delete it with its chain. Until then the backup could be its only copy.
- Opening a backup at the start of Windows, or without the user: keys are never stored.
- Mending damaged backups (core spec 13.6).
- Two backup runs at once. The user closes one and opens the other.
- Paths longer than about 1,000 characters on the drive: WinFsp's limit is 1,023. Such files are in the backup, and RestoreSafe restores them.

## 2. Terms

| Term | Meaning |
|---|---|
| WinFsp | Windows File System Proxy, a driver with which an ordinary program can provide a drive |
| View | The files and folders of one backup set as the drive shows them |
| Block | One encrypted chunk, 8 MiB of content, checked as a whole (core spec 4.5) |

## 3. What the user sees

One window.

| ID | Requirement |
|---|---|
| MS-1 | **Backup directory:** taken from the `config.yaml` beside `MountSafe.exe`, if there is one. MountSafe only reads that file. If it can't, the window says why. Otherwise the user chooses the directory with **Browse…**. Nothing is remembered after the program ends. |
| MS-2 | **List:** the backup runs, newest first, with their folders. Incomplete sets, and differentials without their full backup, are listed but can't be opened, and the list says why. |
| MS-3 | **Open** opens all folders of the chosen run, or only those the user leaves ticked. **Select all** and **Deselect all** above the folders set all ticks at once. |
| MS-3a | **A bar between the two lists** sets their heights, as on Create backup in RestoreSafe. Both lists keep at least three rows. The height is kept until the program ends. |
| MS-4 | **Unlock:** the same questions as a restore: password, YubiKey, recovery code. |
| MS-4a | **While it opens**, a line and a bar say what is going on: looking for the files, unlocking, reading the file lists (which folder, how many of how many), showing the drive. The bar shows how much of the file lists is read; as long as nobody knows how long it takes, it only moves. **Cancel** works all the time. |
| MS-5 | **Drive:** the first free letter from `M:` on, leaving out the letters of network drives that Windows remembers but hasn't connected; the user can choose another. Explorer opens it. Each backed-up folder is a top-level folder, such as `M:\Documents`. The drive is named after the date of the run. |
| MS-6 | While a backup is open, the window names the run and the drive, and says that RestoreSafe can't clean up or delete this backup meanwhile. It has **Show in Explorer** and **Close backup**. |
| MS-7 | **Close backup**, or closing the window, removes the drive. If files on it are open, MountSafe says so and asks first. |
| MS-8 | **Not shown on the drive, but counted in the window with a list:** files the backup skipped (core spec 6.5), and names Windows can't create (core spec 5.2.1). Files that are older than the backup (stale) are on the drive, and listed too. |
| MS-9 | **WinFsp is missing or older than 2.2:** the window says so before the user enters a password, and has a button for the official download page. MountSafe downloads and installs nothing itself. It looks again when the user comes back to the window. |
| MS-10 | **About** shows "WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos" and a link to its repository, as its licence requires. The documentation for users has the same. |

## 4. The view

- **Names, sizes, times and attributes** come from the file list. The change time is shown as recorded.
- **Content** is found through `o` and `off` (core spec 5.1). For a differential, a file with `o = "F"` is in the full backup, at the offset in the full backup's file list.
- **Before the drive appears**, the same checks as at a restore run: the file lists are valid, the differential belongs to this full backup, and every file it takes from there is there (in RestoreSafe `checkBaseLink` and `archive.CheckBaseReferences`; MountSafe calls both).
- `off` is the position of the TAR header, not of the content. A header can take several TAR blocks when the name is long. The reader parses it there, compares name and size with the file list, and takes the position after it as the start of the content.
- Names are compared without regard to case. The file list holds no two names that differ only in case (core spec 5.2).

## 5. Reading

- **Position of block n** in a section: `section offset + n × (5 + 8 MiB + 16)`. Only the last block is shorter.
- **Every block is checked before a byte of it is used**, with the key, number and end marker as in `DecryptStream`. The end marker must be on the last block and on no other.
- **Checksum of the file.** Each block is authenticated, so damage and tampering are found on any read. The SHA-256 of a whole file can be compared only when the whole file was read:
  - A file up to 8 MiB is read and compared completely before its first byte is handed out.
  - A larger file is compared when a program reads it from start to end, as copying does. If it differs, the last read fails.
- **Cache:** decrypted blocks stay in memory, at most 16 (128 MiB), the least recently used is dropped first. A request for a block that is already being read waits for it instead of reading it twice.
- **Several programs at once** may read. RestoreSafe's reader of the part files keeps one file open and isn't made for that, so MountSafe has its own.
- **Errors:** a damaged block gives a read error for the files in it; the others stay readable. If the drive or server with the backup is gone, reads fail until it is back; the MountSafe drive stays. Both show in the window, with the name of the file.

## 6. The drive

- **Driver:** WinFsp 2.2 or newer. Version 2.2 (2026-11-19) fixes several vulnerabilities, among them CVE-2026-3006 and CVE-2026-7162, so older ones are refused.
- **Connection to it:** Like RestoreSafe, MountSafe is built without cgo. It calls `winfsp-x64.dll` directly, through a small package of its own. It loads the DLL only from the folder in which WinFsp is installed.
- **Read-only twice:** the volume is marked read-only (`ReadOnlyVolume`), and MountSafe has no function that writes. WinFsp insists on functions for creating and overwriting; they only refuse.
- **Access:** only the Windows user who opened it. Every file has the same permissions; those of the source aren't in the backup.
- **A crash of MountSafe** removes the drive. Nothing needs to be repaired.

### 6.1 Beside a running RestoreSafe

RestoreSafe knows nothing of MountSafe, and MountSafe doesn't take RestoreSafe's lock (core spec 14): RestoreSafe would take it for a lock left after a lost connection, and a backup would wait for it for five minutes with a wrong explanation.

Instead, MountSafe keeps **every part file of the opened sets open** until the backup is closed, full backups of differentials included, and doesn't allow others to delete them (no `FILE_SHARE_DELETE`). RestoreSafe checks before it deletes a set that each of its parts can be deleted, and leaves the set whole if not (core spec 9). So:

- Backups, restores and verifications run normally while a backup is open.
- If cleanup wants to delete an opened set, that set stays, and RestoreSafe stops the rest of that cleanup, for other folders too, and reports it. The new backup itself is complete. The first cleanup after **Close backup** catches up. **Delete…** in RestoreSafe fails for such a set in the same way.
- Finished sets are never changed by RestoreSafe, so what is open stays valid. A backup made meanwhile is in the list when the list is read again.
- If a set disappears while it is being opened, opening fails with a message, and no drive appears.

If the connection to a server is lost, its protection is lost too. At the next read, MountSafe opens the file again and compares its size. A file of the same size but another backup is found by the check of each block, which includes the hash of the header. If a file is gone or another one, reads fail and the window says so.

## 7. Security

- Keys are held in memory while the backup is open, longer than at a restore, and zeroed on close, like the decrypted blocks. Go's cipher keeps a form of the key that can't be reached, and the file list is text that Go can't overwrite. After **Close backup** nothing refers to them any more, and MountSafe gives the memory back to Windows at once. Single file names can stay in memory until it is used again or the program ends.
- MountSafe writes no decrypted content to disk. **Windows and other programs may:** temporary copies, previews, "recent files" lists, the page file and hibernation. The README says so.
- Any program that runs as the same Windows user can read the drive while it is open, as with VeraCrypt.
- MountSafe writes no log to the backup directory. File names never go into a log.
- No network requests. The download page of WinFsp opens in the browser.

## 8. The code, and staying aligned with RestoreSafe

RestoreSafe is never changed for MountSafe. MountSafe has its own repository and version numbers, and holds a copy of the code it needs.

### 8.1 The copy

- It is in `internal/restoresafe`, as whole packages with their tests: the format, keys and unlocking, the questions and texts of the window (`gui/flow`, `gui/view`), and what they need. `restoresafe.json` lists them.
- **Single files** where MountSafe needs only a part of a package: the dialogs and drawing of the window (`internal/gui/rs_*.go`), the check of a differential against its full backup (`internal/opening/rs_restorepoint.go`), and the driver of the window tests. `restoresafe.json` says which functions of them are kept or dropped, and the few texts that differ, such as the name of a window class.
- **Otherwise only the import paths differ** from the original. The copy is never edited by hand; what MountSafe needs beyond it is in packages of its own. This makes the comparison simple and an update safe.
- `restoresafe.json` names the RestoreSafe release and commit the copy comes from.
- `setwriter` and the restore are used only by tests, to make backups and to compare with a restore. The program doesn't reach any code that changes a file; `architecture.TestNothingWrites` checks it.

### 8.2 The tool `sync`

In [tools/sync](../tools/sync/README.md); it reads RestoreSafe's repository and never writes to it.

| Call | Does |
|---|---|
| `sync <tag or commit>` | Replaces the copy with the code of that RestoreSafe release, or of a commit that no release has yet |
| `sync -check` | Fails if the copy differs from the commit named in `restoresafe.json`. Part of CI on every push |
| `sync -latest` | Fails if RestoreSafe has a newer release than the copy. Runs weekly in CI, so GitHub sends a mail, and before each MountSafe release |

### 8.3 When RestoreSafe has a new release

1. `sync <tag>`, then all tests, the comparison with a restore included.
2. Read RestoreSafe's changelog and the difference in its core spec. MountSafe's own code repeats one thing: the layout of a block (section 5). The tests compare it with the copy.
3. Release MountSafe if users gain something from it.

**If MountSafe is behind:** a backup in a newer format, or with a field the copy doesn't know, is refused, never shown wrongly. MountSafe then says that a newer MountSafe is needed, not a newer RestoreSafe as the copied text does.

### 8.4 MountSafe's own code

| Part | Holds |
|---|---|
| `internal/blocks` | Reading single blocks, the open part files, the cache (section 5) |
| `internal/view` | Folders, files and their content (section 4). Plain Go, tested without a driver |
| `internal/opening` | The list of backups, and opening one with its keys |
| `internal/screen` | What the window shows, and its texts, without a window |
| `internal/winfsp` | The connection to WinFsp (section 6) |
| `internal/gui` | The window, with the toolkit of safekit; its dialogs for unlocking follow those of RestoreSafe |
| `internal/architecture` | Tests of the structure, and that nothing writes |
| `internal/testdrive`, `internal/testdrive/letter` | A drive for the tests, and letters that no two tests get |
| `cmd/mountsafe` | The program |
| `tools/sync`, `tools/icon` | The tool of 8.2, and the one that makes the icon |

## 9. Tests

- **Comparison with a restore:** every file read through the view equals the restored one, for full backups and differentials, with stale and skipped files, long names, empty files and files that end exactly at a block border.
- **Random reads:** any position and length gives the same bytes as the restored file; also many at once, with the race detector.
- **Damage:** one changed byte in any block gives an error, never other content; so do swapped blocks and a missing end.
- **The backups of RestoreSafe 2.0.0** among its test data open.
- **Beside RestoreSafe:** backup, cleanup and deletion with the released `RestoreSafe.exe` while a backup is open (section 6.1), with `scripts/gui-test/Beside-RestoreSafe.ps1` on a local drive, and by the owner on the NAS.
- **On a real drive:** needs WinFsp, which CI installs on its runner.
- **The window:** `scripts/gui-test/Smoke-Open.ps1` opens and closes backups in the real window.
- **By the owner** ([GUIDE-test.md](GUIDE-test.md)): Explorer, Office, a PDF, a photo folder with thumbnails, a video, a large copy, a backup on the NAS, the NAS disappearing, sleep and wake-up, YubiKey.
