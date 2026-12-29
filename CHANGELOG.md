# Changelog

## 0.1.0 (not released)

The first version.

- Opens a backup of RestoreSafe as a drive in Windows Explorer, without restoring it. The drive can only be read, and MountSafe never changes a backup.
- Opens full backups and differentials, with password, YubiKey or recovery code.
- Lists files that aren't on the drive or are older than the backup, and why.
- Needs the free driver [WinFsp](https://winfsp.dev/rel/) 2.2 or newer.
