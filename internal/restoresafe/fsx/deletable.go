package fsx

import (
	"os"

	"golang.org/x/sys/windows"
)

// CheckDeletable returns the error that deleting the file at path would end
// with now, e.g. because another program has it open. It deletes nothing.
func CheckDeletable(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return &os.PathError{Op: "remove", Path: path, Err: err}
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(p, windows.DELETE, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return &os.PathError{Op: "remove", Path: path, Err: err}
	}
	return windows.CloseHandle(h)
}
