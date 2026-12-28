# Security

MountSafe decrypts backups of personal files and shows them on a drive. Its security model is described in
[docs/SPEC-mountsafe.md](docs/SPEC-mountsafe.md) (section 7), that of the backups in RestoreSafe's
[SPEC-core.md](https://github.com/phsc84/RestoreSafe/blob/main/docs/SPEC-core.md) (section 10).

## Reporting a vulnerability

Please report suspected vulnerabilities privately through GitHub's
"Report a vulnerability" (Security tab of this repository), not in a public issue.
Include the version (in the properties of `MountSafe.exe`), the affected part and steps to reproduce.

## Scope

- In scope: `MountSafe.exe`, the release files.
- Out of scope: Windows, the driver WinFsp (report to [its project](https://github.com/winfsp/winfsp)), the firmware and drivers of a YubiKey, programs that open files on the drive.
- A weakness of the backup format or of making backups belongs to [RestoreSafe](https://github.com/phsc84/RestoreSafe).

Never attach real backups, passwords, recovery codes or a `config.yaml` with your paths to a report.
