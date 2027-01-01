# mountsafe: quality report

Written by `go tool quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 3 (Proven).** The goal is level 3. Measured 2027-01-01 at `27022ce`.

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
| 2 | Test coverage of the program | 75 % | 81.0 % | met |
| 2 | Critical packages with 90 % coverage | all | 4 of 4 | met |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | 91.0 % | met |
| 3 | Failures with a test, for each operation that changes files | all | 8 of 8 | met |
| 3 | Serious defects in the last full review | 0 | 0 (2026-12-29) | met |
| 4 | Full reviews in a row without a serious defect | 2 | 2 | met |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | not in use | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/blocks` | 97.5 % | 95 % | 150 of 173 |
| `internal/opening` | 94.4 % | 92 % | 103 of 103 |
| `internal/view` | 98.7 % | 96 % | 108 of 108 |
| `internal/winfsp` | 92.0 % | 83 % | 150 of 186 |

## Above a size limit, without a reason

Measured: 45 files, 260 functions.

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
| 2026-12-29 | Second full review, round 1: the critical packages, the window, the tools and the scripts | 0 | MT-19 to MT-23: the file list and the key stayed in memory after closing; a wrong remedy for a newer file list; a late Cancel without effect (all fixed, none serious) |

## Mutants no test noticed

After each of these changes all tests of the package still passed. Some change nothing that matters; the others show what a test is missing.

<details><summary>internal/blocks: 7</summary>

- `cache.go:139 Cache.recycle: without b.buf, b.content = nil, nil`
- `cache.go:65 Cache.get: without c.evict()`
- `parts.go:126 part.read: return nil for the error os.ErrClosed (no test gets there)`
- `parts.go:50 OpenParts: without p.Close() (no test gets there)`
- `parts.go:51 OpenParts: return nil for the error problem.Errorf("The backup file %s can't be read: %w.", problem.Pat... (no test gets there)`
- `parts.go:83 Parts.Close: without f.file = nil`
- `section.go:106 Section.Block: n >= s.count with >`

</details>

<details><summary>internal/opening: 8</summary>

- `open.go:151 opener.open: return nil for the error err (no test gets there)`
- `open.go:156 opener.open: return nil for the error forMountSafe(err) (no test gets there)`
- `open.go:161 opener.open: return nil for the error problem.Errorf("The backup %s changed while it was opened.", info.E... (no test gets there)`
- `open.go:220 openSet.source: return nil for the error err (no test gets there)`
- `open.go:235 openSet.read: return nil for the error err (no test gets there)`
- `open.go:242 openSet.read: return nil for the error err`
- `open.go:72 Open: return nil for the error err (no test gets there)`
- `open.go:80 Open: return nil for the error err (no test gets there)`

</details>

<details><summary>internal/view: 4</summary>

- `file.go:124 file.checkWhole: return nil for the error f.differs()`
- `file.go:44 file.ReadAt: off >= f.size with >`
- `file.go:95 file.open: f.header+r.n+f.size > f.data.Size() with >=`
- `tree.go:79 New: winfsp.Fold(winfsp.NameOf(n.children[i])) < winfsp.Fold(winfsp.Name... with <=`

</details>

<details><summary>internal/winfsp: 25</summary>

- `callbacks.go:124 openNode: info.NormalizedName != nil && size <= info.NormalizedNameSize with ||`
- `callbacks.go:124 openNode: not (info.NormalizedName != nil)`
- `callbacks.go:124 openNode: not (size <= info.NormalizedNameSize)`
- `callbacks.go:124 openNode: size <= info.NormalizedNameSize with <`
- `callbacks.go:99 Drive.find: i >= 0 with >`
- `library.go:107 functions: return nil for the error fmt.Errorf("WinFsp doesn't tell its version: %w", windows.NTStatus(... (no test gets there)`
- `library.go:110 functions: return nil for the error err (no test gets there)`
- `library.go:125 functions: return nil for the error fmt.Errorf("WinFsp can't be used: %w", err) (no test gets there)`
- `library.go:82 load: errors.Is(err, windows.ERROR_MOD_NOT_FOUND) || errors.Is(err, windo... with &&`
- `mount.go:114 letterTaken: return nil for the error fmt.Errorf("Windows doesn't name the drives: %w", err) (no test gets there)`
- `mount.go:127 Drive.Close: without syscall.SyscallN(d.lib.stop, d.handle)`
- `mount.go:151 Drive.opened: d.open[n.ID()]-- for d.open[n.ID()]++`
- `mount.go:168 ownerReadsOnly: return nil for the error fmt.Errorf("Windows doesn't name the current user: %w", err) (no test gets there)`
- `mount.go:54 Mount: return nil for the error err (no test gets there)`
- `mount.go:60 Mount: return nil for the error err (no test gets there)`
- `mount.go:72 Mount: without params.Version = uint16(unsafe.Sizeof(params))`
- `mount.go:77 Mount: return nil for the error err (no test gets there)`
- `mount.go:81 Mount: return nil for the error err (no test gets there)`
- `mount.go:84 Mount: without d.pin.Pin(ops)`
- `mount.go:86 Mount: without d.pin.Unpin() (no test gets there)`
- `mount.go:87 Mount: return nil for the error fmt.Errorf("WinFsp can't create the drive: %w", windows.NTStatus(st... (no test gets there)`
- `mount.go:92 Mount: not (uint32(status) == statusObjectNameTaken) (no test gets there)`
- `mount.go:95 Mount: return nil for the error fmt.Errorf("the drive letter %s can't be used: %w", letter, windows... (no test gets there)`
- `mount.go:98 Mount: without d.release() (no test gets there)`
- `mount.go:99 Mount: return nil for the error fmt.Errorf("WinFsp can't start the drive: %w", windows.NTStatus(sta... (no test gets there)`

</details>
