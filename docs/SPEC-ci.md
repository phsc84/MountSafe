# Specification: CI

| | |
|---|---|
| Status | Living |
| Readers | Whoever changes `.github/workflows` or `scripts/ci`. How to use CI and fix a failing job is in [GUIDE-ci.md](GUIDE-ci.md) |

## 1. The runner

The checks are defined once, in the program `ci` of [safekit](https://github.com/phsc84/safekit) ([its specification](https://github.com/phsc84/safekit/blob/main/docs/SPEC-ci.md)), which MountSafe shares with RestoreSafe, TidySafe and DeskSafe. The version in use is in `go.mod`; `go tool ci` runs it, on a PC the same way as on GitHub.

## 2. What is MountSafe's own

| File | Holds |
|---|---|
| `scripts/ci/ci.json` | the settings, the same as RestoreSafe's |
| `scripts/ci/test-coverage-floors.txt` | the coverage floors |
| `scripts/ci/gui-smoke.ps1` | the job `gui`: builds the program with coverage and runs `scripts/gui-test/Smoke-Open.ps1` |
| `scripts/ci/install-winfsp.ps1` | installs the driver on the runner, in a pinned version with a pinned checksum |
| `docs/quality/project.json` | the critical packages, and the copy that isn't measured |

## 3. The workflows

- **`ci.yml`:** the jobs `static`, `test`, `race`, `fuzz` and `gui` on every push to a branch. Their names are the required checks of [release-branch.json](../.github/rulesets/release-branch.json); renaming one means changing both.
- **The driver:** `test`, `race` and `gui` install WinFsp and set `MOUNTSAFE_NEEDS_WINFSP`. With it, a test that needs the driver fails when it is missing; without it, on a PC without WinFsp, it is skipped.
- **The copy:** `static` also runs `sync -check` against RestoreSafe's repository.
- **`restoresafe.yml`:** runs `sync -latest` every Monday. It fails when RestoreSafe has a newer release than the copy, and GitHub then sends a mail.
- **`mutation.yml`:** mutation testing, started by a branch `mutation/...` ([SPEC-quality.md](SPEC-quality.md) section 7).
