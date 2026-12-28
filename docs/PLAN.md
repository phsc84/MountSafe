# Plan: MountSafe 1.0

| | |
|---|---|
| Status | Written 2026-12-28, waits for the owner's review; nothing is built |
| Goal | A separate program opens a RestoreSafe backup as a read-only drive in Windows Explorer |
| Specification | [SPEC-mountsafe.md](SPEC-mountsafe.md), cited as "spec" |

# Open

| ID | What | Acceptance | Who |
|---|---|---|---|
| MT-1 | **Trial of the driver.** A throwaway program shows a drive with invented files through WinFsp 2.2, called from Go without cgo. Also: can the CI runner install WinFsp? | Explorer browses and copies; 20 programs reading at once for 10 minutes without a crash; the drive is gone after the program is killed. **If this fails, the work stops here**, and the owner decides again | Developer |
| MT-2 | **The project:** build, CI and documents as in RestoreSafe, TidySafe and DeskSafe, with safekit | CI is green on an empty window | Developer |
| MT-3 | **The copy of RestoreSafe's code** and the tool `sync` (spec 8) | `sync -check` fails after a changed, missing or additional file in the copy; the copied tests pass | Developer |
| MT-4 | **Read any place in a backup:** single blocks, parallel reading of the part files, the cache (spec 5) | The tests of spec 9 on random reads and damage | Developer |
| MT-5 | **Beside a running RestoreSafe:** the part files stay open and can't be deleted (spec 6.1) | With the released `RestoreSafe.exe`, on a local drive and on the NAS: a backup runs while a backup is open; cleanup and **Delete…** leave the open sets whole | Developer; NAS: owner |
| MT-6 | **The view:** folders, files and content of full backups and differentials, checksums (spec 4 and 5) | The comparison with a restore of spec 9 | Developer |
| MT-7 | **The drive:** the view through WinFsp, read-only, for one user; check of the installed version (spec 6) | Creating, changing, renaming and deleting on the drive fail; another Windows user has no access; WinFsp 2.1 is refused | Developer |
| MT-8 | **The window** (spec 3) with the unlock dialogs, the texts in one place, an icon in the style of the family, and a scripted test | MS-1 to MS-10 | Developer |
| MT-9 | **Owner tests**, once, over everything (spec 9), and the quality measurement | Passed | Owner |

Order: MT-1 first, as everything depends on it. MT-3 copies from a released RestoreSafe, so it is best done after the release of RestoreSafe 2.4.0. MT-5 follows MT-4, as it can change the design.

Next free ID: MT-10.

# Questions for the owner

| | Question | Proposal |
|---|---|---|
| Q1 | Does the MountSafe ZIP contain the WinFsp installer? Its licence allows it | No, a link to the official page: then nobody installs an outdated driver from an old ZIP |
| Q2 | Does the backup close by itself when the PC is locked? | No, programs with open files would get errors. The window says that the backup is open |

# Decisions of the owner

- 2026-12-28: MountSafe is a separate program, read-only for good. The driver WinFsp is accepted.
- 2026-12-28: **RestoreSafe doesn't change for MountSafe, not at all.** MountSafe copies the code it needs, and is responsible for staying aligned.
