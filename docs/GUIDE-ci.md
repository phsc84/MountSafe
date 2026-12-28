# Guide: CI of MountSafe

| | |
|---|---|
| Status | Living |
| Covers | The CI jobs of MountSafe: what each checks, and what is MountSafe's own |
| General part | [GUIDE-ci.md of safekit](https://github.com/phsc84/safekit/blob/main/docs/GUIDE-ci.md), with the same sections: how to read a result, run a job on the PC, and fix a failure |

## 1. Overview

| Job | Checks | On the PC | Section |
|---|---|---|---|
| `static` | formatting, `go vet`, the release build, staticcheck, known vulnerabilities, dead code, the list of third-party code, size of functions and files; on GitHub also that the copy of RestoreSafe's code is unchanged | `go tool ci static` | 3 |
| `test` | `go test`, the coverage floor of each package, every benchmark once | `go tool ci test` | 4 |
| `race` | `go test -race` | GitHub only (needs a gcc) | 5 |
| `fuzz` | every fuzz target for 30 seconds | `go tool ci fuzz` | 6 |
| `gui` | opening and closing backups through the real window, and what the drive shows | `go tool ci gui` | 7 |

Before a push: `go tool ci fast` (`static` and `test`). Logs are in `sandbox\ci\<job>\`.

## 2. Fixing a failure: the routine

Find the failing step, reproduce it on the PC, fix the cause and not the check: the general guide, section 2.

## 3. static

- **The copy** (`sync -check`): someone edited a file in `internal/restoresafe` or an `rs_*.go`. Undo it: `go run ./tools/sync <commit in restoresafe.json>` writes the copy again. See [tools/sync](../tools/sync/README.md).
- **deadcode** finds a function of a copied single file that MountSafe doesn't use: add it to `drop` in `restoresafe.json`.
- **size** doesn't count the copy in `internal/restoresafe`.

## 4. test

- Tests on a real drive need WinFsp and are skipped without it. They take free drive letters and give them back.
- `TestSameAsARestore` (`internal/opening`) is the most important one: what the drive shows is what RestoreSafe's own code restores.
- `TestNothingWrites` (`internal/architecture`) fails when the program can reach a function that writes. Find another way; add it to the list of harmless ones only if it can't reach a backup, with the reason.

## 5. race

Nothing of its own.

## 6. fuzz

MountSafe's own target is `FuzzReadAt` in `internal/blocks`: any position and length gives the bytes that were encrypted. The other targets are RestoreSafe's.

## 7. gui

[scripts/ci/gui-smoke.ps1](../scripts/ci/gui-smoke.ps1) builds the program and runs [Smoke-Open.ps1](../scripts/gui-test/Smoke-Open.ps1), hands off mouse and keyboard meanwhile. On failure, look at the screenshots in `sandbox\ci\gui\work\open\shots`, on GitHub in the artifact `gui-screenshots`.

## 8. When RestoreSafe has a new release

The workflow `RestoreSafe` turns red. The steps are in [SPEC-mountsafe.md](SPEC-mountsafe.md) section 8.3.
