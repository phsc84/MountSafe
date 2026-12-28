package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// MaxEditSize is the size of the largest configuration file that can be
// edited in the app, in bytes.
const MaxEditSize = 512 << 10

// ReadText returns the text of the configuration file at path for editing
// (GUI spec ST-15). A text that an editor would change by showing it, such as
// one in another encoding than UTF-8, is an error.
func ReadText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", problem.Errorf("config.yaml can't be read: %w.", err)
	}
	switch text := string(data); {
	case len(data) > MaxEditSize:
		return "", problem.New("config.yaml is too large to edit it here.").WithRemedy("Open it in another editor.")
	case !utf8.ValidString(text), strings.Contains(text, "\x00"):
		return "", problem.New("config.yaml isn't a text in UTF-8.").WithRemedy("Open it in another editor and save it as UTF-8.")
	default:
		return text, nil
	}
}

// CheckText reports what is wrong with text as a configuration file, as Load
// would.
func CheckText(text string) error {
	_, err := parse([]byte(text))
	return err
}

// SaveText replaces the configuration file at path with text (GUI spec
// ST-13). It writes nothing when text doesn't load, or when the file no
// longer holds before, the text that ReadText returned: another program has
// changed it. The file is then either the old or the new one, never a part.
func SaveText(path, before, text string) error {
	if err := CheckText(text); err != nil {
		return err
	}
	now, err := os.ReadFile(path)
	if err != nil {
		return problem.Errorf("config.yaml can't be read: %w.", err)
	}
	if string(now) != before {
		return problem.New("Another program has changed config.yaml since you opened it.").WithRemedy("Copy what you changed, close this window and edit the file again.")
	}
	if text == before {
		return nil
	}
	if err := writeFile(path, []byte(text)); err != nil {
		return problem.Errorf("config.yaml can't be written: %w.", err).WithRemedy("Check that the file isn't read-only and that you may write to its folder.")
	}
	return nil
}

// writeFile replaces the configuration file at path with data and keeps its
// permissions. When path is a symbolic link, the file it leads to is
// replaced, not the link.
func writeFile(path string, data []byte) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	return replaceFile(path, data, fileMode(path))
}

// fileMode returns the permissions of the file at path, for its copy or its
// successor.
func fileMode(path string) os.FileMode {
	if fi, err := os.Stat(path); err == nil {
		return fi.Mode().Perm()
	}
	return 0o600
}

var (
	lineInError    = regexp.MustCompile(`^config\.yaml (?:is invalid: |has (?:an )?unknown settings?: '[^']*' \()line (\d+)`)
	settingInError = regexp.MustCompile(`^Invalid '([a-z0-9_.]+)'`)
)

// LineOf returns the line of text (from 1) that err, an error of CheckText
// for text, is about; 0 when it is about none.
func LineOf(text string, err error) int {
	var p *problem.Error
	if !errors.As(err, &p) {
		return 0
	}
	if m := lineInError.FindStringSubmatch(p.Msg); m != nil {
		n, _ := strconv.Atoi(m[1]) //nolint:errcheck // digits; 0 when there are too many
		return n
	}
	key := ""
	if m := settingInError.FindStringSubmatch(p.Msg); m != nil {
		key = m[1]
	} else if strings.HasPrefix(p.Msg, "Invalid exclude pattern ") {
		key = "exclude"
	}
	doc, err := document([]byte(text))
	if key == "" || err != nil {
		return 0
	}
	root := topMapping(doc)
	if block, child, nested := strings.Cut(key, "."); nested {
		_, root = lookup(root, block)
		key = child
	}
	if k, _ := lookup(root, key); k != nil {
		return k.Line
	}
	return 0
}
