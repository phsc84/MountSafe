# Plan: MountSafe 1.0

| | |
|---|---|
| Status | 2026-12-29: built; waits for the owner's test |
| Goal | A separate program opens a RestoreSafe backup as a read-only drive in Windows Explorer |
| Specification | [SPEC-mountsafe.md](SPEC-mountsafe.md), cited as "spec" |

# Open

| ID | What | Who | State |
|---|---|---|---|
| MT-9 | **Owner tests**, once, over everything: [GUIDE-test.md](GUIDE-test.md) | Owner | Numbers 1 to 6 and 22 to 24 passed on 2026-12-29; the others are open |
| MT-5 | **On the NAS**, beside a running RestoreSafe: numbers 16, 17 and 20 of the checklist. On a local drive it is tested with RestoreSafe 2.3.0 | Owner | Open |
| MT-10 | **GitHub:** a repository, with the rules for `main`. Only then CI, the race detector and the weekly look at RestoreSafe's releases run | Owner decides, developer does it | Open |
| MT-11 | **Mutation testing** of the critical packages, for quality level 3. It runs only on GitHub, so after MT-10 | Developer | Open |
| MT-12 | **`sync v2.4.0`** once RestoreSafe 2.4.0 is released; until then the copy is of a commit before it | Developer | Waits |

Next free ID: MT-16.

# Decisions of the owner

- 2026-12-28: MountSafe is a separate program, read-only for good. The driver WinFsp is accepted.
- 2026-12-28: **RestoreSafe doesn't change for MountSafe, not at all.** MountSafe copies the code it needs, and is responsible for staying aligned.
- 2026-12-28 (Q1): The ZIP doesn't contain the installer of WinFsp, but links to its page: nobody installs an outdated driver from an old ZIP.
- 2026-12-28 (Q2): The backup doesn't close by itself when the PC is locked: programs with open files would get errors.
- 2026-12-29 (Q3): Version 1.0 needs quality level 3.

# Done

| ID | What |
|---|---|
| MT-1 | The driver, called from Go without cgo: 20 programs reading at once for 10 minutes, and the end of a killed program |
| MT-2 | Build, CI settings and documents in the scheme of the family |
| MT-3 | The copy of RestoreSafe's code and `tools/sync` |
| MT-4 | Reading any place in a backup |
| MT-6 | The folders and files of a backup, compared with a restore |
| MT-7 | The read-only drive for one user |
| MT-8 | The window, the icon, and a scripted test |
| MT-13 | A bar between the two lists to change their heights (owner, 2026-12-29) |
| MT-14 | **Select all** and **Deselect all** for the folders (owner, 2026-12-29) |
| MT-15 | A bar shows the progress while a backup opens (owner, 2026-12-29) |
