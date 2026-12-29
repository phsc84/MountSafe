# sync

Keeps the copy of RestoreSafe's code aligned (spec 8). It reads RestoreSafe's repository and never writes to it.

| Call | Does |
|---|---|
| `go run ./tools/sync v2.4.0` | Replaces the copy with the code of that release |
| `go run ./tools/sync <commit>` | The same with a commit that no release has yet |
| `go run ./tools/sync -check` | Fails if the copy differs from the commit in `restoresafe.json` |
| `go run ./tools/sync -latest` | Fails if RestoreSafe has a newer release than the copy |

`-from <folder>` reads a local clone instead of GitHub.

`restoresafe.json` in the root says what is copied:

- `packages`: folders below RestoreSafe's `internal`, copied with their subfolders to `internal/restoresafe`.
- `root`: files of RestoreSafe's root, copied there too.
- `files`: single files of packages that MountSafe needs only in part, as `place here: file there`.
- `replace`: texts that differ in a file, each `[RestoreSafe's text, MountSafe's text]`. Each has to occur exactly once, so `sync` fails when RestoreSafe changes the place.
- `keep`: the only declarations taken of a file.
- `drop`: declarations of a file that MountSafe has no use for, such as `badgeColors` or `app.dialogOwner`. Imports only they need go with them.

`keep`, `drop` and `replace` name the files by their place in MountSafe.

Besides that, only import paths change. Never edit a copied file by hand.
