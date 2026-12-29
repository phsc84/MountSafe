# Plan: MountSafe 1.0

| | |
|---|---|
| Status | 2026-12-29: built; the owner tests passed; quality level 3 |
| Goal | A separate program opens a RestoreSafe backup as a read-only drive in Windows Explorer |
| Specification | [SPEC-mountsafe.md](SPEC-mountsafe.md), cited as "spec" |

# Open

| ID | What | Who | State |
|---|---|---|---|
| MT-12 | **`sync v2.4.0`** once RestoreSafe 2.4.0 is released; until then the copy is of a commit before it | Developer | Waits |
| MT-17 | **A lost click in the window test:** on the PC, 2 of about 190 simulated clicks on **Open** had no effect, though the button was enabled. The cause is unknown; perhaps somebody used the PC meanwhile. The test doesn't repeat the click, so that it shows if it happens again | Developer | Watch |
| MT-18 | **Show in Explorer** asks Windows to open the drive from MountSafe's own process. If MountSafe crashed in that moment, it might stay behind and only a restart would end it, as in the tests of MT-11. Never seen in use. A separate `explorer.exe` would rule it out | Developer | Idea |

Next free ID: MT-19.

# Decisions of the owner

- 2026-12-28: MountSafe is a separate program, read-only for good. The driver WinFsp is accepted.
- 2026-12-28: **RestoreSafe doesn't change for MountSafe, not at all.** MountSafe copies the code it needs, and is responsible for staying aligned.
- 2026-12-28 (Q1): The ZIP doesn't contain the installer of WinFsp, but links to its page: nobody installs an outdated driver from an old ZIP.
- 2026-12-28 (Q2): The backup doesn't close by itself when the PC is locked: programs with open files would get errors.
- 2026-12-29 (Q3): Version 1.0 needs quality level 3.
- 2026-12-29: MountSafe becomes part of RestoreSafe with its version 2.5.0 (SF-94 to SF-97 in [its plan](https://github.com/phsc84/RestoreSafe/blob/dev/docs/PLAN.md)). MountSafe 1.0 is released all the same, once it is at level 3: it is useful now, and daily use tests the code before RestoreSafe takes it over. The decision of 2026-12-28 that RestoreSafe doesn't change holds for MountSafe as a separate program, so until then.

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
| MT-9 | The owner tests, all numbers of [GUIDE-test.md](GUIDE-test.md) (passed 2026-12-29) |
| MT-5 | The same on the NAS, beside a running RestoreSafe (passed 2026-12-29) |
| MT-16 | The text while unlocking no longer speaks of a password only: a YubiKey alone takes as long (owner, 2026-12-29) |
| MT-10 | The public repository on GitHub with the rules for `main` (2026-12-29) |
| MT-11 | Mutation testing: 90.9 % of the deliberate bugs are noticed, so quality level 3 is reached (2026-12-29). The tests read a drive from another process now: one that crashes while it uses its own drive can't be ended |
