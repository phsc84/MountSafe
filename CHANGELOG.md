# Changelog

All notable changes to this project are documented in this file.

This project follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.0] - 2027-01-01

The first version.

- Opens a backup of RestoreSafe as a drive in Windows Explorer, without restoring it. The drive can only be read, and MountSafe never changes a backup.
- Opens full backups and differentials of RestoreSafe 2.0 to 2.4, with password, YubiKey or recovery code.
- Opens all folders of a backup or only those you choose.
- Lists files that aren't on the drive or are older than the backup, and why.
- Needs the free driver [WinFsp](https://winfsp.dev/rel/) 2.2 or newer.
