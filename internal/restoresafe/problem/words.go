package problem

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/sys/windows"
)

// The words of a message (CONTRIBUTING section 6): a path once and as
// Windows writes it, and what the system reports in plain words, without the
// name of the function that failed. Errorf and Format apply them, so no
// message words a system error itself.

// Path is p as a message shows it: "C:\Backups\Docs" for "C:/Backups/Docs"
// from config.yaml. Control characters, which a damaged backup may have in
// its names, are replaced: they could forge lines of the log.
func Path(p string) string {
	if p == "" {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return unicode.ReplacementChar
		}
		return r
	}, filepath.Clean(p))
}

// systemWords are the causes a user meets, as they follow "…: ". Any other
// error of Windows keeps its own text.
var systemWords = map[windows.Errno]string{
	windows.ERROR_FILE_NOT_FOUND:                  "it doesn't exist",
	windows.ERROR_PATH_NOT_FOUND:                  "the folder or drive doesn't exist",
	windows.ERROR_INVALID_DRIVE:                   "the drive doesn't exist",
	windows.ERROR_ACCESS_DENIED:                   "Windows denies access",
	windows.ERROR_WRITE_PROTECT:                   "the drive is write-protected",
	windows.ERROR_NOT_READY:                       "the drive isn't ready",
	windows.ERROR_CRC:                             "the drive reports an error",
	windows.ERROR_IO_DEVICE:                       "the drive reports an error",
	windows.ERROR_SHARING_VIOLATION:               "another program is using it",
	windows.ERROR_LOCK_VIOLATION:                  "another program is using it",
	windows.ERROR_HANDLE_DISK_FULL:                "the drive is full",
	windows.ERROR_DISK_FULL:                       "the drive is full",
	windows.ERROR_REM_NOT_LIST:                    "the computer on the network can't be reached",
	windows.ERROR_BAD_NETPATH:                     "the computer on the network can't be reached",
	windows.ERROR_NETWORK_UNREACHABLE:             "the computer on the network can't be reached",
	windows.ERROR_HOST_UNREACHABLE:                "the computer on the network can't be reached",
	windows.ERROR_BAD_NET_NAME:                    "the shared folder doesn't exist",
	windows.ERROR_NETNAME_DELETED:                 "the network connection was lost",
	windows.ERROR_UNEXP_NET_ERR:                   "the network connection was lost",
	windows.ERROR_SEM_TIMEOUT:                     "the drive didn't answer in time",
	windows.ERROR_CONNECTION_ABORTED:              "the network connection was lost",
	windows.ERROR_LOGON_FAILURE:                   "the user name or password for the network drive is wrong",
	windows.ERROR_FILE_EXISTS:                     "it already exists",
	windows.ERROR_ALREADY_EXISTS:                  "it already exists",
	windows.ERROR_INVALID_NAME:                    "Windows doesn't allow the name",
	windows.ERROR_BAD_PATHNAME:                    "Windows doesn't allow the path",
	windows.ERROR_FILENAME_EXCED_RANGE:            "the path is too long",
	windows.ERROR_DIR_NOT_EMPTY:                   "the folder isn't empty",
	windows.ERROR_DIRECTORY:                       "it isn't a folder",
	windows.ERROR_VIRUS_INFECTED:                  "the virus scanner blocks it",
	windows.ERROR_CLOUD_FILE_PROVIDER_NOT_RUNNING: "it is only in the cloud, and the cloud program isn't running",
	windows.ERROR_CLOUD_FILE_NETWORK_UNAVAILABLE:  "it is only in the cloud, and the network isn't available",
}

// Reason words err as the cause in a sentence, "…: the drive is full":
// without a full stop, a remedy, the path it is about, or the name of the
// function that failed.
func Reason(err error) string {
	text, _ := reason(err)
	return inSentence(text)
}

// reason returns the Reason of err as it begins a sentence of its own, and
// the path that it leaves out, "" for none.
func reason(err error) (text, path string) {
	// A message RestoreSafe worded already, whoever wrapped it.
	var e *Error
	if errors.As(err, &e) {
		text, _ := Split(err)
		return strings.TrimSuffix(text, "."), ""
	}
	// An error that knows its words.
	var w interface{ Words() string }
	if errors.As(err, &w) {
		return w.Words(), ""
	}
	// The system's error, alone or at the end of another text.
	path, words, inner := system(err)
	if inner == nil {
		return strings.TrimSuffix(err.Error(), "."), ""
	}
	full := err.Error()
	if rest, ok := strings.CutSuffix(full, inner.Error()); ok {
		return rest + words, path
	}
	return strings.TrimSuffix(full, "."), ""
}

// inSentence begins a message as part of a sentence: "The folder …" goes on
// in lower case, a name ("Docs", "YubiKey") stays.
func inSentence(s string) string {
	first, _, _ := strings.Cut(s, " ")
	switch first {
	case "The", "This", "A", "An", "No", "Not", "One", "Another", "Too", "Some", "Wrong":
		return strings.ToLower(s[:1]) + s[1:]
	}
	return s
}

// startsLower reports whether s begins with one of the words that systemWords
// and Words begin with.
func startsLower(s string) bool {
	first, _, _ := strings.Cut(s, " ")
	return first == "it" || first == "the" || first == "another"
}

// system finds the outermost error of the operating system in err's chain:
// the path it is about, its cause in words, and the error, nil for none.
func system(err error) (path, words string, inner error) {
	var pe *fs.PathError
	var le *os.LinkError
	var se *os.SyscallError
	var no windows.Errno
	switch {
	case errors.As(err, &pe):
		return pe.Path, causeWords(pe.Err), pe
	case errors.As(err, &le):
		return le.New, causeWords(le.Err), le
	case errors.As(err, &se):
		return "", causeWords(se.Err), se
	case errors.As(err, &no):
		return "", causeWords(no), no
	case errors.Is(err, fs.ErrNotExist):
		return "", causeWords(fs.ErrNotExist), fs.ErrNotExist
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "", causeWords(io.ErrUnexpectedEOF), io.ErrUnexpectedEOF
	}
	return "", "", nil
}

func causeWords(err error) string {
	var no windows.Errno
	if errors.As(err, &no) {
		if words, ok := systemWords[no]; ok {
			return words
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return systemWords[windows.ERROR_FILE_NOT_FOUND]
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "it ends too early"
	}
	return strings.TrimSuffix(err.Error(), ".")
}

// SystemCode is the Windows error number behind err, 0 for none: the log
// has it next to the words.
func SystemCode(err error) int {
	var no windows.Errno
	if errors.As(err, &no) && no < 1<<29 { // above, Go's own numbers
		return int(no)
	}
	return 0
}

// worded shows err by its Reason in a message and keeps it in the chain.
type worded struct {
	err  error
	text string
}

func (w *worded) Error() string { return w.text }
func (w *worded) Unwrap() error { return w.err }

// Format formats a message as fmt.Sprintf does, with its errors worded by
// Reason. An error about a path that the message doesn't name names it.
func Format(format string, args ...any) string {
	return fmt.Sprintf(format, wordErrors(format, args)...)
}

// wordErrors returns args with every error replaced by its worded form.
func wordErrors(format string, args []any) []any {
	out := make([]any, len(args))
	paths := map[int]string{}
	for i, a := range args {
		err, ok := a.(error)
		if !ok {
			out[i] = a
			continue
		}
		text, path := reason(err)
		if i > 0 || !strings.HasPrefix(format, "%") {
			text = inSentence(text)
		} else if path == "" && startsLower(text) && !errors.As(err, new(*Error)) {
			text = strings.ToUpper(text[:1]) + text[1:] // "it doesn't exist"; a folder's name stays
		}
		out[i] = &worded{err: err, text: text}
		if path != "" {
			paths[i] = Path(path)
		}
	}
	if len(paths) == 0 {
		return out
	}
	// Which paths does the message name already, in full or by file name?
	named := fmt.Errorf(format, out...).Error()
	for i, path := range paths {
		if base := filepath.Base(path); !strings.Contains(named, path) && (len(base) < 2 || !strings.Contains(named, base)) {
			w := out[i].(*worded)
			w.text = path + ": " + w.text
		}
	}
	return out
}
