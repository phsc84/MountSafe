# mountsafe: quality report

Written by `go tool quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 2 (Maintainable).** The goal is level 3. Measured 2026-12-29 at `6c973d8`.

## Conditions

| Level | Condition | Target | Now | State |
|---|---|---|---|---|
| 1 | Findings of gofmt | 0 | 0 | met |
| 1 | Findings of vet | 0 | 0 | met |
| 1 | Findings of staticcheck | 0 | 0 | met |
| 1 | Findings of govulncheck | 0 | 0 | met |
| 1 | Findings of deadcode | 0 | 0 | met |
| 1 | Findings of tests | 0 | 0 | met |
| 1 | Checks run before every merge | yes | CI (`static`, `test`) on every push, required for `main` | met |
| 2 | Functions with a complexity over 20 | 0 without a reason | 0 | met |
| 2 | Functions over 100 lines | 0 without a reason | 0 | met |
| 2 | Files over 500 lines | 0 without a reason | 0 | met |
| 2 | Test coverage of the program | 75 % | 79.9 % | met |
| 2 | Critical packages with 90 % coverage | all | 4 of 4 | met |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | not measured | **unknown** |
| 3 | Failures with a test, for each operation that changes files | all | 8 of 8 | met |
| 3 | Serious defects in the last full review | 0 | 0 (2026-12-29) | met |
| 4 | Full reviews in a row without a serious defect | 2 | 1 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | not in use | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/blocks` | 95.0 % | not measured |  |
| `internal/opening` | 91.2 % | not measured |  |
| `internal/view` | 93.7 % | not measured |  |
| `internal/winfsp` | 93.7 % | not measured |  |

## Above a size limit, without a reason

Measured: 42 files, 244 functions.

None.

## Failure tests

| Operation | crash | disk full | drive missing | cancel |
|---|---|---|---|---|
| Open a backup | `internal/winfsp TestKilled` | n/a: MountSafe writes nothing | `internal/opening TestDriveGone` | `internal/opening TestCancelledOpening` |
| Read from the drive | `internal/winfsp TestKilled` | n/a: MountSafe writes nothing | `internal/blocks TestLostConnection` | `internal/winfsp TestCloseRemovesTheDrive` |

## Full reviews

| Date | Review | Serious defects | Items |
|---|---|---|---|
| 2026-12-29 | First full review of the critical packages, before the owner tests | 0 | An unusable WinFsp stayed loaded and could not be updated (fixed, not serious) |

## Mutants no test noticed

After each of these changes all tests of the package still passed. Some change nothing that matters; the others show what a test is missing.
