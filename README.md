# MountSafe

Opens a backup made by [RestoreSafe](https://github.com/phsc84/RestoreSafe) as a drive in Windows Explorer, without restoring it first. Look at an old version of a file, open it, or copy it out.

**The drive can only be read, and MountSafe never changes a backup.**

## Before you start

- Windows 10 or 11 (64-bit)
- [WinFsp](https://winfsp.dev/rel/) 2.2 or newer, a free driver that lets programs provide a drive. Run its installer; the part "Core" is enough.
- A backup made by RestoreSafe 2.0 or newer, and its password, YubiKey or recovery code

## Use

1. [Download](https://github.com/phsc84/MountSafe/releases) the newest version, extract it to any folder and start `MountSafe.exe`. If Windows shows "Windows protected your PC", click **More info**, then **Run anyway**: MountSafe isn't signed with a paid certificate.
2. If RestoreSafe's `config.yaml` is in the same folder, MountSafe takes the backup directory from it. Otherwise choose it with **Browse…**.
3. Choose a backup. If you don't need all of its folders, remove the ticks of the others, or use **Deselect all** and tick the ones you need.
4. Click **Open** and unlock the backup as in RestoreSafe. Explorer shows the drive.
5. When you are done, click **Close backup** or close the window. The drive disappears.

MountSafe lists files that aren't on the drive because the backup couldn't read them, and files that are older than the backup.

## Good to know

- **RestoreSafe can go on working** while a backup is open. It just can't delete that backup: its cleanup then ends with a warning and catches up next time.
- **The drive is yours alone.** Other Windows users have no access. Programs you run yourself can read it while it is open.
- **Traces of files:** MountSafe writes nothing decrypted to disk, but Windows and the programs you open files with may: temporary copies, previews, lists of recent files, the page file.
- **The drive stays open when you lock the PC.** Close the backup if you don't want that.
- **Damage:** MountSafe checks what it reads. A damaged file gives an error, never wrong content. To check a whole backup, use **Verify** in RestoreSafe.
- **Paths** longer than about 1,000 characters can't be opened on the drive. RestoreSafe restores them.

## Licence

GNU General Public License 3.0, see [LICENSE](LICENSE). Third-party code: [THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES).

MountSafe uses WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos, <https://github.com/winfsp/winfsp>.

## Development

How to build and test it is in [docs/GUIDE-development.md](docs/GUIDE-development.md); all documents are listed in [docs/README.md](docs/README.md).
