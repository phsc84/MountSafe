package manifest

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// CheckWindowsName returns why Windows can't create the path p (a path
// ValidatePath accepts) under its name, or nil (core spec 5.2.1): a control
// character or one of < > " | ? *, a name ending with a dot or a space,
// which Windows would strip, or a device name such as CON or COM1, which
// Windows would open as the device. A backup leaves such an entry out
// and a restore doesn't create it. Readers don't refuse it: backups made
// before 2.2 may hold such names, and everything else in them restores.
//
// A name with half of a surrogate pair, such as an emoji a program cut in
// two, is refused too, although Windows has it: Go returns it as text that
// isn't valid UTF-8, and JSON would change it.
func CheckWindowsName(p string) error {
	if !utf8.ValidString(p) {
		return fmt.Errorf("%q contains an incomplete character", p)
	}
	for _, seg := range strings.Split(p, "/") {
		for _, c := range seg {
			switch {
			case c < 0x20:
				return fmt.Errorf("%q contains a control character", seg)
			case strings.ContainsRune(`<>"|?*`, c):
				return fmt.Errorf("%q contains %q", seg, c)
			}
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return fmt.Errorf("%q ends with a dot or a space", seg)
		}
		if isDeviceName(seg) {
			return fmt.Errorf("%q is a device name", seg)
		}
	}
	// Go's rule also covers the device names with superscript digits.
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		return fmt.Errorf("%q is a name Windows reserves", p)
	}
	return nil
}

// isDeviceName reports whether Windows reserves the name seg for a device:
// CON, PRN, AUX, NUL, CONIN$, CONOUT$, COM and LPT with a digit 0-9 or a
// superscript ¹ ² ³, in any case. Only the bare name: Windows 11, which
// RestoreSafe requires, creates aux.c or COM1.txt as files.
func isDeviceName(seg string) bool {
	base := strings.ToUpper(seg)
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	port, digit, ok := strings.Cut(base, "COM")
	if !ok || port != "" {
		port, digit, ok = strings.Cut(base, "LPT")
	}
	if !ok || port != "" {
		return false
	}
	return (len(digit) == 1 && digit[0] >= '0' && digit[0] <= '9') || digit == "¹" || digit == "²" || digit == "³"
}

// ValidatePath checks that p is a clean, relative, forward-slash path that
// cannot escape the restore directory.
func ValidatePath(p string) error {
	invalid := func(reason string) error {
		return problem.Errorf("The backup holds a path that isn't allowed (%s): %s.", reason, problem.Path(p)).WithRemedy("Don't use this backup; use only unmodified backups from a source you trust.")
	}
	if strings.Trim(p, " ") == "" {
		return invalid("empty")
	}
	if !utf8.ValidString(p) {
		return invalid("incomplete character")
	}
	if strings.ContainsAny(p, "\\:\x00") {
		return invalid("backslash, drive marker, or NUL")
	}
	if strings.HasPrefix(p, "/") {
		return invalid("absolute path")
	}
	if path.Clean(p) != p {
		return invalid("not a clean path")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return invalid("path traversal")
		}
	}
	return nil
}
