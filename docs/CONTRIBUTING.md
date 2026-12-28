# Contributing

The rules of the project. They are those of [RestoreSafe](https://github.com/phsc84/RestoreSafe/blob/main/docs/CONTRIBUTING.md); this document has the short form and what differs.

## 1. Branches and pull requests

- Work on a branch, one for each item of [PLAN.md](PLAN.md) or small group of them. Until version 1.0 it goes into `main` with a pull request.
- Merge with a merge commit, and only when every check is green. Before pushing: `go tool ci fast`.

## 2. Commits

- One purpose per commit; every commit builds and passes the tests.
- The message says what and why. Commits written with an AI assistant end with its `Co-Authored-By:` line.

## 3. CI

The jobs are explained in [GUIDE-ci.md](GUIDE-ci.md).

## 4. CHANGELOG.md

A change users notice adds an entry in the same commit, short and in plain words. So does a dependency of the program, also a newer copy of RestoreSafe's code, under **Dependencies**.

## 5. Rules of the code

- **RestoreSafe never changes for MountSafe.** MountSafe adapts to it.
- **Never edit the copy** in `internal/restoresafe` or a file `rs_*.go`: `tools/sync` writes them. Take code from RestoreSafe rather than write it again.
- **Nothing writes.** The program must not reach a function that changes a file. No log, no settings, no temporary files.
- **Correct content or an error.** No byte goes to a program before its block passed the check.
- **Layers:** imports point downward only, as the documentation of [internal/architecture](../internal/architecture/doc.go) says. Its tests enforce this and the rules above.
- **Errors the user sees are `problem.Error`s**, with what happened and what the user can do. All texts of the window are in `internal/screen/strings.go`.
- **Pointers to Windows and WinFsp** are converted to `uintptr` only in the arguments of the call.

## 6. Releases

1. All dependencies are up to date, and the copy is that of RestoreSafe's newest release (`go run ./tools/sync -latest`).
2. The scripts of [GUIDE-development.md](GUIDE-development.md) section 5 and the checklist [GUIDE-test.md](GUIDE-test.md) have passed.
3. The version in `winres/winres.json`, the changelog and `release-notes/<version>.md` are in `main`. `.\scripts\build-release.ps1` builds the ZIP and prints the command for the tag.
