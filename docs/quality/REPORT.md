# mountsafe: quality report

Written by `go tool quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 1 (Clean).** The goal is level 3. Measured 2026-12-29 at `a3c90d2`.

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
| 2 | Functions with a complexity over 20 | 0 without a reason | 2 | **open** |
| 2 | Functions over 100 lines | 0 without a reason | 0 | met |
| 2 | Files over 500 lines | 0 without a reason | 0 | met |
| 2 | Test coverage of the program | 75 % | 78.3 % | met |
| 2 | Critical packages with 90 % coverage | all | 2 of 4 | **open** |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | not measured | **unknown** |
| 3 | Failures with a test, for each operation that changes files | all | 8 of 8 | met |
| 3 | Serious defects in the last full review | 0 | no full review yet | **open** |
| 4 | Full reviews in a row without a serious defect | 2 | 0 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | not in use | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/blocks` | 95.0 % | not measured |  |
| `internal/opening` | 87.2 % | not measured |  |
| `internal/view` | 93.7 % | not measured |  |
| `internal/winfsp` | 83.1 % | not measured |  |

## Above a size limit, without a reason

Measured: 42 files, 237 functions.

| Where | Value |
|---|---|
| `internal/gui/app.go app.message` | 22 complexity |
| `internal/screen/choose.go ChooseOf` | 21 complexity |

## Failure tests

| Operation | crash | disk full | drive missing | cancel |
|---|---|---|---|---|
| Open a backup | `internal/winfsp TestKilled` | n/a: MountSafe writes nothing | `internal/opening TestDriveGone` | `internal/opening TestCancelledOpening` |
| Read from the drive | `internal/winfsp TestKilled` | n/a: MountSafe writes nothing | `internal/blocks TestLostConnection` | `internal/winfsp TestCloseRemovesTheDrive` |

## Full reviews

| Date | Review | Serious defects | Items |
|---|---|---|---|

## Mutants no test noticed

After each of these changes all tests of the package still passed. Some change nothing that matters; the others show what a test is missing.
