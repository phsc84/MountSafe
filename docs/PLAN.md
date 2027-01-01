# Plan: MountSafe 1.0

| | |
|---|---|
| Status | 2027-01-01: 1.0.0 is released. What comes next is its move into RestoreSafe 2.5.0 (SF-94 to SF-97 there); what daily use shows is fixed before |
| Goal | A separate program opens a RestoreSafe backup as a read-only drive in Windows Explorer |
| Specification | [SPEC-mountsafe.md](SPEC-mountsafe.md), cited as "spec" |

# Open

| ID | What | Who | State |
|---|---|---|---|
| MT-17 | **A lost click in the window test:** on the PC, 2 of about 190 simulated clicks on **Open** had no effect, though the button was enabled. The cause is unknown; perhaps somebody used the PC meanwhile. The review of 2026-12-29 found no way for the program to drop a click: **Open** is enabled only when nothing stands against opening. The test doesn't repeat the click, so that it shows if it happens again | Developer | Watch |

Next free ID: MT-28.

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
| MT-19 | Round 1 (2026-12-29): after **Close backup**, the file list and the key stayed in memory until the program ended, because a goroutine went on waiting for the end of the drive. It ends now, and the memory goes back to Windows (measured: 104 MB before, 15 MB now) |
| MT-20 | Round 1: a file list of a newer version asked for another RestoreSafe instead of a newer MountSafe |
| MT-21 | Round 1: **Cancel** in the moment the drive was made had no effect; the backup opened all the same |
| MT-22 | Round 1: when many files fail at once, as after a lost connection, the window lists them together instead of one by one |
| MT-23 | Round 1, clean-up: the contents of a folder that isn't on the drive are recognized by the folder, not by their order; one function for the name of a file instead of two; an unused constant and a parameter that was always the same are gone |
| MT-24 | safekit 1.0.0, and the copy of RestoreSafe from its `dev` of 2026-12-30 (SF-98 to SF-103), so that the copied dialogs heed what safekit reports now |
| MT-12 | The copy is that of RestoreSafe 2.4.0. With it, the driver of the window test reads a list again that the window fills anew meanwhile |
| MT-25 | The window test looked for the progress bar at the moment **Open** was enabled after **Cancel**; the window hides the bar just after that. The test waits for it now |
| MT-26 | `sync -check -latest` only looked for a newer release and ignored `-check` without a word. It is refused now, as the test asks; the test passed before only because the copy was of no release |
| MT-27 | safekit 1.2.0: the bar between the two lists moves without flicker |
| MT-18 | Decided against in round 1: **Show in Explorer** through a separate `explorer.exe`. It opens another window each time, while Windows itself shows the one that is there. The hang it would rule out needs a crash in that very moment |
