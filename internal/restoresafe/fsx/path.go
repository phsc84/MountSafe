package fsx

import (
	"os"
	"path/filepath"
	"strings"
)

// ResolveDir returns path unchanged if it is absolute, otherwise joins it with base.
func ResolveDir(path, base string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

// SourceDuplicateWarningFmt is the warning shown when a source directory
// resolves to the same normalized path as an earlier entry. The single %s is
// the resolved path of the first (kept) occurrence.
const SourceDuplicateWarningFmt = "the same folder as %s; it is backed up once"

// NormalizePathKey returns a canonical lowercase key for path deduplication.
// Cleans the path, normalises separators to backslash, and lowercases the result.
func NormalizePathKey(path string) string {
	cleaned := filepath.Clean(path)
	cleaned = strings.ReplaceAll(cleaned, "/", `\`)
	return strings.ToLower(cleaned)
}

// SameFolder reports whether a and b, two paths that differ at most in case,
// are the same file or folder. In a folder where names are case-sensitive, as
// some that Linux programs on Windows use, "Data" and "data" are two. When
// Windows doesn't tell, they count as the same.
func SameFolder(a, b string) bool {
	if a == b {
		return true
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA != nil || errB != nil || os.SameFile(ia, ib)
}
