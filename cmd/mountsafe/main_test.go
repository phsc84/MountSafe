package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOptions(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "config.yaml")
	if o := options(dir); o.Dir != "" || o.ConfigErr != nil {
		t.Errorf("without a file: %+v", o)
	}
	for content, want := range map[string]string{
		"source_directories: [\"C:/a\"]\nbackup_directory: \"D:/My/Backups\"\n": `D:\My\Backups`,
		"source_directories: [\"C:/a\"]\nbackup_directory: \"Backups\"\n":       filepath.Join(dir, "Backups"),
		"backup_directory: [": "",
	} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		o := options(dir)
		if o.Dir != want || (o.ConfigErr == nil) != (want != "") {
			t.Errorf("%q: %+v", content, o)
		}
		if after, err := os.ReadFile(name); err != nil || string(after) != content {
			t.Errorf("%q was changed", content)
		}
	}
}
