package manifest

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzValidatePath checks that a path ValidatePath accepts never leads out
// of the restore destination, and that one CheckWindowsName also accepts is
// a name Windows creates as it is.
func FuzzValidatePath(f *testing.F) {
	for _, seed := range []string{"a", "a/b.txt", "../a", "a/../../b", "C:/x", "//server/share", "a\b", "con", "a/./b", " a", "a:b",
		"CON", "aux.c", "a/NUL.txt", "com1", "LPT9.log", "COM\u00b9", "con .txt", "a.", "a ", "dir./b", "a|b", "a?b", "a*", "<a>", `a"b`, "a\tb", "a\x1fb", "console", "com10", "lpt"} {
		f.Add(seed)
	}
	dest := filepath.Join("C:\\", "restore", "dest")
	f.Fuzz(func(t *testing.T, p string) {
		if ValidatePath(p) != nil {
			return
		}
		joined := filepath.Join(dest, filepath.FromSlash(p))
		rel, err := filepath.Rel(dest, joined)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			t.Fatalf("ValidatePath accepted %q, which joins to %q outside %q", p, joined, dest)
		}
		if filepath.VolumeName(joined) != filepath.VolumeName(dest) {
			t.Fatalf("ValidatePath accepted %q, which changes the volume: %q", p, joined)
		}
		if CheckWindowsName(p) == nil && !filepath.IsLocal(filepath.FromSlash(p)) {
			t.Fatalf("CheckWindowsName accepted %q, which Go says Windows reserves", p)
		}
	})
}

// One case per rule of core spec 5.2.1 beyond ValidatePath, and names that
// only look like them.
func TestCheckWindowsName(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]string{
		"a\x01b":        "control character",
		"dir/a\tb.txt":  "control character",
		"a<b":           `contains '<'`,
		"a>b":           `contains '>'`,
		`a"b`:           `contains '"'`,
		"dir/a|b":       `contains '|'`,
		"a?":            `contains '?'`,
		"*.txt":         `contains '*'`,
		"name.":         "ends with a dot or a space",
		"dir./file.txt": "ends with a dot or a space",
		"name ":         "ends with a dot or a space",
		"CON":           "device name",
		"con":           "device name",
		"dir/Aux":       "device name",
		"prn":           "device name",
		"COM0":          "device name",
		"lpt9":          "device name",
		"COM\u00b9":     "device name",
		"lpt\u00b3":     "device name",
		"CONIN$":        "device name",
		"conout$":       "device name",
	} {
		err := CheckWindowsName(p)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CheckWindowsName(%q) = %v, want %q", p, err, want)
		}
	}
	for _, p := range []string{"a", "dir/file.txt", "console", "CONFIG.SYS", "com10", "lpt", "COM⁴", "conin", "auxiliary.c", "aux.c", "dir/NUL.tar.gz", "PRN .txt", "lpt9.log", "COM¹.txt", "conout$.log", ".gitignore", "a b/c d", "naïve 😀.txt", "dir/..hidden"} {
		if err := CheckWindowsName(p); err != nil {
			t.Errorf("CheckWindowsName(%q) = %v, want nil", p, err)
		}
	}
}
