package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

const validText = "# my settings\r\nsource_directories:\r\n  - \"C:/Data\"\r\nbackup_directory: \"C:/Backups\"\r\n"

func textFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// holds checks that the file at path has text and that nothing else is left
// beside it.
func holds(t *testing.T, path, text string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != text {
		t.Errorf("the file holds %q (%v), want %q", data, err, text)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Errorf("beside the file: %v (%v)", entries, err)
	}
}

func TestReadText(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", validText, "\ufeffä: 😀\n", strings.Repeat("#", MaxEditSize)} {
		if got, err := ReadText(textFile(t, text)); err != nil || got != text {
			t.Errorf("%.20q: %.20q, %v", text, got, err)
		}
	}
	for text, want := range map[string]string{
		"a: \"Andr\xe9\"\n":                    "UTF-8", // saved as ANSI
		"\xff\xfea\x00:\x00":                   "UTF-8", // as UTF-16
		"a\x00b":                               "UTF-8",
		strings.Repeat("#", MaxEditSize) + "#": "too large",
	} {
		_, err := ReadText(textFile(t, text))
		if msg, remedy := problem.Split(err); !strings.Contains(msg, want) || remedy == "" {
			t.Errorf("%.20q: %v", text, err)
		}
	}
	if _, err := ReadText(filepath.Join(t.TempDir(), "config.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that isn't there: %v", err)
	}
}

func TestSaveText(t *testing.T) {
	path := textFile(t, validText)
	changed := validText + "retention_keep: 3\r\n"
	if err := SaveText(path, validText, changed); err != nil {
		t.Fatal(err)
	}
	holds(t, path, changed)

	// A text that doesn't load is not written.
	if err := SaveText(path, changed, changed+"retention: 3\r\n"); err == nil || !strings.Contains(err.Error(), "'retention' (line 6)") {
		t.Errorf("an unknown setting: %v", err)
	}
	holds(t, path, changed)

	// Neither is one over the change of another program.
	if err := SaveText(path, validText, validText+"log_level: debug\r\n"); err == nil || !strings.Contains(err.Error(), "Another program") {
		t.Errorf("changed meanwhile: %v", err)
	}
	holds(t, path, changed)

	// Nothing to save writes nothing.
	before := StampOf(path)
	if err := SaveText(path, changed, changed); err != nil || StampOf(path) != before {
		t.Errorf("an unchanged text: %v", err)
	}
}

func TestSaveTextFails(t *testing.T) {
	path := textFile(t, validText)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o600) }) //nolint:errcheck
	err := SaveText(path, validText, validText+"log_level: debug\r\n")
	if msg, remedy := problem.Split(err); !strings.Contains(msg, "can't be written") || remedy == "" {
		t.Errorf("a read-only file: %v", err)
	}
	holds(t, path, validText)
	if err := SaveText(filepath.Join(t.TempDir(), "config.yaml"), validText, validText); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that is gone: %v", err)
	}
}

func TestSaveTextKeepsALink(t *testing.T) {
	path := textFile(t, validText)
	link := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	changed := validText + "log_level: debug\r\n"
	if err := SaveText(link, validText, changed); err != nil {
		t.Fatal(err)
	}
	holds(t, path, changed)
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is a file now: %v, %v", fi, err)
	}
}

func TestLineOf(t *testing.T) {
	t.Parallel()
	const head = "source_directories:\n  - \"C:/Data\"\nbackup_directory: \"C:/Backups\"\n"
	for text, want := range map[string]int{
		head + "\tretention_keep: 3\n":                         4, // a tab
		head + "retention_keep: many\n":                        4, // not a number
		head + "\nretention: 3\n":                              5, // unknown
		head + "retention: 3\nkeep: 4\n":                       4, // two of them
		head + "log_level: \"line 9\"\n":                       4, // a wrong value, found by its key
		head + "\ndifferential:\n  max_size_percent: 101\n":    6,
		head + "exclude:\n  - \"../x\"\n":                      4,
		"source_directories: []\nbackup_directory: \"C:/B\"\n": 0, // about no line
	} {
		err := CheckText(text)
		if err == nil {
			t.Errorf("%q loads", text)
			continue
		}
		if got := LineOf(text, err); got != want {
			t.Errorf("%q: line %d, want %d (%v)", text, got, want, err)
		}
	}
	if CheckText(head) != nil || LineOf(head, nil) != 0 || LineOf(head, errors.New("x")) != 0 {
		t.Error("a line without an error of the text")
	}
}
