# Specification: Refactoring rounds

| | |
|---|---|
| Status | Living |
| Covers | What differs from RestoreSafe's [SPEC-refactoring.md](https://github.com/phsc84/RestoreSafe/blob/main/docs/SPEC-refactoring.md), which holds here too: when a round starts, the baseline, the review checklist, the form of an item |

## 1. Constraints in MountSafe

- **The copied code isn't refactored here.** `internal/restoresafe` and the files `rs_*.go` change only through `tools/sync`. What should be better there is suggested to RestoreSafe.
- **MountSafe stays unable to write.** `architecture.TestNothingWrites` holds in every round; its list of harmless functions grows only with a reason.
- **What a program reads stays the same** as a restore writes; the comparison in `internal/opening` holds in every round.

## 2. More for the review checklist

- Is a Go pointer that Windows or WinFsp keeps still valid, and is every handle given back exactly once?
- Can a request arrive while the drive is being closed?
- Does an error reach both the program that reads and the window?
- Is anything decrypted left behind after **Close backup**, in memory or on disk?
- Does MountSafe repeat a rule of RestoreSafe that it could call instead?
