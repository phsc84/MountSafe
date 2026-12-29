//go:build windows

package fsx

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// FinalPath returns the path Windows resolves path to, through junctions,
// symbolic links and mount points, in the case the file system stores: two
// paths of the same folder have the same final path (core spec 6.4.2). For a
// path that doesn't exist yet, the nearest folder of it that exists is
// resolved and the rest appended. Without any, or on an error, it returns
// path cleaned.
func FinalPath(path string) string {
	path = filepath.Clean(path)
	rest := ""
	for probe := path; ; {
		if final, ok := ResolvePath(probe); ok {
			return filepath.Join(final, rest)
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return path
		}
		rest = filepath.Join(filepath.Base(probe), rest)
		probe = parent
	}
}

// ResolvePath returns the path Windows resolves path to, as FinalPath does,
// and false when path doesn't exist or can't be opened.
func ResolvePath(path string) (string, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // FILE_NAME_NORMALIZED | VOLUME_NAME_DOS, both 0
	if err != nil || int(n) >= len(buf) {
		return "", false
	}
	final := windows.UTF16ToString(buf[:n])
	switch {
	case strings.HasPrefix(final, `\\?\UNC\`):
		final = `\\` + final[len(`\\?\UNC\`):]
	case strings.HasPrefix(final, `\\?\`):
		final = final[len(`\\?\`):]
	}
	return final, true
}

// IsWithin reports whether path is dir or lies inside it, compared without
// regard to case. Both should be final paths (FinalPath).
func IsWithin(path, dir string) bool {
	p, d := NormalizePathKey(path), strings.TrimSuffix(NormalizePathKey(dir), `\`)
	return p == d || strings.HasPrefix(p, d+`\`)
}
