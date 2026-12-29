package problem

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// wordsErr is an error that knows its words, as yubikey.HRESULTError.
type wordsErr struct{}

func (wordsErr) Error() string { return "SomeFunction: 0x1234" }
func (wordsErr) Words() string { return "the prompt was cancelled" }

// unreadable words its cause itself, as archive's error of a source file.
type unreadable struct{ err error }

func (unreadable) Error() string   { return "big.bin can't be read." }
func (u unreadable) Unwrap() error { return u.err }

// CONTRIBUTING section 6: a path once, as Windows writes it, the cause in
// plain words, no function names, and the remedy of the cause kept.
func TestErrorfWordsTheCause(t *testing.T) {
	t.Parallel()
	const p = `M:\1-src\_big`
	gone := &fs.PathError{Op: "GetFileAttributesEx", Path: p, Err: windows.ERROR_FILE_NOT_FOUND}
	full := &fs.PathError{Op: "write", Path: `D:\Backups\part.enc`, Err: windows.ERROR_DISK_FULL}
	typed := New("The drive is gone.").WithRemedy("Connect it.")
	for _, c := range []struct {
		name string
		got  *Error
		want string
	}{
		{"a path the message names", Errorf("%s can't be read: %w.", Path("M:/1-src/_big"), gone), p + " can't be read: it doesn't exist."},
		{"a path the message doesn't name", Errorf("The backup can't be written: %w.", full), `The backup can't be written: D:\Backups\part.enc: the drive is full.`},
		{"a path named by its file name", Errorf("The part part.enc can't be written: %w.", full), "The part part.enc can't be written: the drive is full."},
		{"a worded cause", Errorf("Docs wasn't backed up: %w.", typed), "Docs wasn't backed up: the drive is gone. Remedy: Connect it."},
		{"a worded cause, wrapped", Errorf("Docs wasn't backed up: %w.", fmt.Errorf("Part 2: %w", typed)), "Docs wasn't backed up: Part 2: The drive is gone. Remedy: Connect it."},
		{"a name at the start stays", Errorf("Backup: %w.", Errorf("docs is empty.")), "Backup: docs is empty."},
		{"the system's error in a text", Errorf("It stopped: %w.", fmt.Errorf("reading: %w", gone)), "It stopped: M:\\1-src\\_big: reading: it doesn't exist."},
		{"an error with words", Errorf("%w.", fmt.Errorf("call: %w", wordsErr{})), "The prompt was cancelled."},
		{"a rename", Errorf("The folder can't get its name: %w.", &os.LinkError{Op: "rename", Old: `C:\a`, New: `C:\docs`, Err: windows.ERROR_ACCESS_DENIED}), `The folder can't get its name: C:\docs: Windows denies access.`},
		{"a truncated file", Errorf("The header can't be read: %w.", io.ErrUnexpectedEOF), "The header can't be read: it ends too early."},
		{"a file that doesn't exist, without its path", Errorf("The log can't be read: %w.", fs.ErrNotExist), "The log can't be read: it doesn't exist."},
		{"a call without a path", Errorf("The folder can't be read: %w.", os.NewSyscallError("readdir", windows.ERROR_NOT_READY)), "The folder can't be read: the drive isn't ready."},
		{"a system error worded by another text", Errorf("It stopped: %w.", unreadable{gone}), "It stopped: big.bin can't be read."},
		{"an error of another package", Errorf("The header is damaged: %w.", errors.New("invalid character 'G'.")), "The header is damaged: invalid character 'G'."},
		{"no error", Errorf("Size %d.", 3), "Size 3."},
	} {
		if got := c.got.Error(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if err := Errorf("%s can't be read: %w.", p, gone); !errors.Is(err, fs.ErrNotExist) || SystemCode(err) != 2 {
		t.Error("the cause must stay reachable, with its number")
	}
	if e := New("It is gone.").WithCause(gone); !errors.Is(e, fs.ErrNotExist) || e.Error() != "It is gone." || SystemCode(typed) != 0 {
		t.Errorf("WithCause keeps the text and the cause, got %v", e)
	}
	if got := Reason(New("The drive is gone.")); got != "the drive is gone" {
		t.Errorf("Reason = %q", got)
	}
	if text, remedy := Split(Errorf("Docs: %w.", typed).WithRemedy("Other.")); text != "Docs: the drive is gone." || remedy != "Other." {
		t.Errorf("a remedy of its own wins: %q, %q", text, remedy)
	}
	if text, _ := Split(gone); text != p+": it doesn't exist" {
		t.Errorf("an error of the system alone: %q", text)
	}
}

// An error of Windows that has no words of its own keeps Windows' text, and
// never the name of the function.
func TestRealSystemErrorsHaveNoFunctionName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, errOpen := os.Open(filepath.Join(dir, "missing", "a.txt"))
	errMkdir := os.Mkdir(dir, 0o750)
	_, errRead := os.ReadFile(dir)
	_, errStat := os.Stat(filepath.Join(dir, "missing"))
	for _, err := range []error{errOpen, errMkdir, errRead, errStat, windows.ERROR_INVALID_PARAMETER} {
		text := Errorf("It can't be done: %w.", err).Error()
		for _, bad := range []string{"CreateFile", "GetFileAttributes", "open ", "mkdir ", "read ", "..", `\\`} {
			if strings.Contains(text, bad) {
				t.Errorf("%v: %q contains %q", err, text, bad)
			}
		}
	}
}

func TestPath(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"C:/Backups//Docs/": `C:\Backups\Docs`, "//nas/share/x": `\\nas\share\x`, "": "",
		"a/line\nbreak\x1b": "a\\line\uFFFDbreak\uFFFD",
	} {
		if got := Path(in); got != want {
			t.Errorf("Path(%q) = %q, want %q", in, got, want)
		}
	}
}
