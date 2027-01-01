package container

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// What a drive can't read back is damaged; what is only out of reach isn't.
// The message and the number of the error stay the same for both.
func TestADriveThatCantReadAPartMeansDamage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "part")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	real := readPart
	t.Cleanup(func() { readPart = real })
	for code, damaged := range map[windows.Errno]bool{
		windows.ERROR_CRC:                 true,
		windows.ERROR_READ_FAULT:          true,
		windows.ERROR_DATA_CHECKSUM_ERROR: true, // ReFS
		windows.ERROR_IO_DEVICE:           true,
		windows.ERROR_FILE_CORRUPT:        true,
		windows.ERROR_NETNAME_DELETED:     false,
		windows.ERROR_LOCK_VIOLATION:      false,
		windows.ERROR_NOT_READY:           false,
		windows.ERROR_GEN_FAILURE:         false,
		// The program of a cloud folder doesn't answer (SF-118).
		windows.ERROR_CLOUD_FILE_REQUEST_TIMEOUT:     false,
		windows.ERROR_CLOUD_FILE_PROVIDER_TERMINATED: false,
		windows.ERROR_CANT_ACCESS_FILE:               false,
	} {
		readPart = func(*os.File, []byte, int64) (int, error) {
			return 0, &os.PathError{Op: "read", Path: path, Err: code}
		}
		r, err := newPartsReader([]string{path})
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.ReadAt(make([]byte, 4), 0)
		r.Close()
		if errors.Is(err, ErrDrive) != damaged || problem.SystemCode(err) != int(code) || !strings.Contains(err.Error(), "can't be read: ") || strings.Contains(err.Error(), ErrDrive.Error()) {
			t.Errorf("error %d: damaged %v, %v", code, !damaged, err)
		}
	}
	if cause := partCause(io.ErrClosedPipe); errors.Is(cause, ErrDrive) {
		t.Errorf("an error that isn't of Windows: %v", cause)
	}
}
