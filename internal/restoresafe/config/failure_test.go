package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/testutil/drive"

	"golang.org/x/sys/windows"
)

const changedText = validText + "log_level: debug\r\n"

// atStep calls f before a step of the replacement of the file.
func atStep(t *testing.T, step string, f func(tmp string) error) {
	t.Helper()
	testHookReplace = func(s, tmp string) error {
		if s != step {
			return nil
		}
		return f(tmp)
	}
	t.Cleanup(func() { testHookReplace = nil })
}

// Until the last step the file is the old one, and the new one is complete
// beside it: a crash at any moment leaves one of the two. What it leaves
// doesn't get in the way of the next save.
func TestSaveTextSurvivesACrash(t *testing.T) {
	path := textFile(t, validText)
	left := path + ".1.tmp"
	atStep(t, "rename", func(tmp string) error {
		if data, err := os.ReadFile(path); err != nil || string(data) != validText {
			t.Errorf("before the last step the file holds %q, %v", data, err)
		}
		data, err := os.ReadFile(tmp)
		if err != nil || string(data) != changedText {
			t.Errorf("before the last step the new file holds %q, %v", data, err)
		}
		return errors.Join(os.WriteFile(left, data, 0o600), errors.New("the power is gone"))
	})
	if SaveText(path, validText, changedText) == nil {
		t.Fatal("no error")
	}
	if _, err := Load(path); err != nil {
		t.Errorf("after the crash: %v", err)
	}
	testHookReplace = nil
	if err := SaveText(path, validText, changedText); err != nil {
		t.Errorf("the next save: %v", err)
	}
	if err := os.Remove(left); err != nil {
		t.Fatal(err)
	}
	holds(t, path, changedText)
}

func TestSaveTextOnAFullDisk(t *testing.T) {
	path := textFile(t, validText)
	atStep(t, "write", func(string) error { return windows.ERROR_DISK_FULL })
	if err := SaveText(path, validText, changedText); !errors.Is(err, windows.ERROR_DISK_FULL) || !strings.Contains(err.Error(), "can't be written") {
		t.Errorf("error %v", err)
	}
	holds(t, path, validText)
}

func TestSaveTextWhenTheDriveIsGone(t *testing.T) {
	dir := t.TempDir()
	root, unplug := drive.Map(t, dir)
	path := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(path, []byte(validText), 0o600); err != nil {
		t.Fatal(err)
	}
	atStep(t, "rename", func(string) error { unplug(); return nil })
	if err := SaveText(path, validText, changedText); err == nil {
		t.Error("saved on a drive that is gone")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "config.yaml")); err != nil || string(data) != validText {
		t.Errorf("the file holds %q, %v", data, err)
	}
}
