package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const theirFile = `package gui

import (
	"fmt"
	"strings"

	"github.com/phsc84/restoresafe/internal/fsx"
)

// title is the title.
const title = "RestoreSafe"

// gone isn't needed.
func gone() string { return strings.ToUpper(title) }

func (a *app) owner() int { return 1 }

// stays is needed.
func stays() { fmt.Println(title, fsx.X) }
`

func example() (*settings, map[string][]byte) {
	return &settings{
		Root:     []string{"embed.go"},
		Packages: []string{"fsx"},
		Files:    map[string]string{"internal/gui/rs_a.go": "internal/gui/a.go", "internal/own/rs_a.go": "internal/gui/a.go"},
		Replace:  map[string][][2]string{"internal/gui/rs_a.go": {{`"RestoreSafe"`, `"MountSafe"`}}},
		Drop:     map[string][]string{"internal/gui/rs_a.go": {"gone", "app.owner"}},
		Keep:     map[string][]string{"internal/own/rs_a.go": {"stays", "title"}},
	}, map[string][]byte{
		"embed.go":               []byte("package restoresafe\n"),
		"internal/fsx/x.go":      []byte("package fsx\n\nconst X = 1\n"),
		"internal/fsx/sub/t.txt": []byte("a \"github.com/phsc84/restoresafe\"\n"),
		"internal/gui/a.go":      []byte(theirFile),
		"internal/gui/b.go":      []byte("package gui\n"),
	}
}

func TestConvert(t *testing.T) {
	s, theirs := example()
	ours, err := s.convert(theirs)
	if err != nil {
		t.Fatal(err)
	}
	if len(ours) != 5 || ours["internal/restoresafe/embed.go"] == nil || ours["internal/restoresafe/fsx/x.go"] == nil {
		t.Errorf("files: %d", len(ours))
	}
	if string(ours["internal/restoresafe/fsx/sub/t.txt"]) != string(theirs["internal/fsx/sub/t.txt"]) {
		t.Error("a file that isn't Go was changed")
	}
	want := `package gui

import (
	"fmt"

	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
)

// title is the title.
const title = "MountSafe"

// stays is needed.
func stays() { fmt.Println(title, fsx.X) }
`
	if got := string(ours["internal/gui/rs_a.go"]); strings.ReplaceAll(got, "\n\n\n", "\n\n") != want {
		t.Errorf("got:\n%s", got)
	}
	if got := string(ours["internal/own/rs_a.go"]); strings.ReplaceAll(got, "\n\n\n", "\n\n") != strings.ReplaceAll(want, "MountSafe", "RestoreSafe") {
		t.Errorf("only what is kept:\n%s", got)
	}
}

func TestConvertRefuses(t *testing.T) {
	for what, change := range map[string]func(s *settings, theirs map[string][]byte){
		"a package that is gone":             func(s *settings, _ map[string][]byte) { s.Packages = []string{"other"} },
		"a file that is gone":                func(_ *settings, theirs map[string][]byte) { delete(theirs, "internal/gui/a.go") },
		"a text that is gone":                func(s *settings, _ map[string][]byte) { s.Replace["internal/gui/rs_a.go"][0][0] = "other" },
		"a text that is there twice":         func(s *settings, _ map[string][]byte) { s.Replace["internal/gui/rs_a.go"][0][0] = "title" },
		"a declaration that is gone":         func(s *settings, _ map[string][]byte) { s.Drop["internal/gui/rs_a.go"] = []string{"other"} },
		"a declaration to keep that is gone": func(s *settings, _ map[string][]byte) { s.Keep["internal/own/rs_a.go"] = []string{"other"} },
		"replacements in a file not taken":   func(s *settings, _ map[string][]byte) { s.Replace["internal/gui/b.go"] = nil },
		"drops in a file not taken":          func(s *settings, _ map[string][]byte) { s.Drop["internal/gui/b.go"] = nil },
		"a file that isn't Go":               func(_ *settings, theirs map[string][]byte) { theirs["embed.go"] = []byte("no Go") },
	} {
		s, theirs := example()
		change(s, theirs)
		if _, err := s.convert(theirs); err == nil {
			t.Errorf("%s: no error", what)
		}
	}
}

func TestWriteAndCompare(t *testing.T) {
	s, theirs := example()
	want, err := s.convert(theirs)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	old := filepath.Join(root, "internal", "restoresafe", "old.go")
	if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{old, filepath.Join(root, "internal", "own.go")} {
		if err := os.WriteFile(f, []byte("package x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.compare(root, want); err == nil || !strings.Contains(err.Error(), "old.go isn't in RestoreSafe") || !strings.Contains(err.Error(), "embed.go is missing") {
		t.Errorf("before: %v", err)
	}
	if err := s.write(root, want); err != nil {
		t.Fatal(err)
	}
	if err := s.compare(root, want); err != nil {
		t.Errorf("after: %v", err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("a file that isn't copied any more is still there")
	}
	if _, err := os.Stat(filepath.Join(root, "internal", "own.go")); err != nil {
		t.Error("MountSafe's own file is gone")
	}
	if err := os.WriteFile(filepath.Join(root, "internal", "gui", "rs_a.go"), []byte("package gui\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.compare(root, want); err == nil || !strings.Contains(err.Error(), "rs_a.go differs") {
		t.Errorf("changed by hand: %v", err)
	}
}

// TestFetch reads a commit and a tag of a small repository.
func TestFetch(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath="}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	s, theirs := example()
	run("init", "-q")
	for name, content := range theirs {
		p := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")
	run("commit", "-q", "-m", "x")
	run("tag", "v1.0.0")
	byTag, commit, err := s.fetch(repo, "v1.0.0")
	if err != nil || len(commit) != 40 || len(byTag) != 5 {
		t.Fatalf("%d files of %q: %v", len(byTag), commit, err)
	}
	s.Repository = repo // and without a clone, as from GitHub
	remote, again, err := s.fetch("", "v1.0.0")
	if err != nil || again != commit || len(remote) != 5 {
		t.Errorf("%d files of %q: %v", len(remote), again, err)
	}
	if _, _, err := s.fetch(repo, "v9.9.9"); err == nil {
		t.Error("a release that isn't there was read")
	}
	if _, _, err := s.fetch(repo, ""); err == nil {
		t.Error("no commit was read")
	}
	if err := s.latest(); err == nil {
		t.Error("a copy of a commit counts as the newest release")
	}
	s.Release = "v1.0.0"
	if err := s.latest(); err != nil {
		t.Error(err)
	}
	run("tag", "v1.0.1")
	if err := s.latest(); err == nil {
		t.Error("a newer release wasn't noticed")
	}
}

func TestSave(t *testing.T) {
	name := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(name, []byte("{\n  \"release\": \"\",\n  \"commit\": \"abc\",\n  \"root\": [\"embed.go\"]\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := readSettings(name)
	if err != nil {
		t.Fatal(err)
	}
	s.Release, s.Commit = "v2.4.0", "def"
	if err := s.save(name); err != nil {
		t.Fatal(err)
	}
	if s, err = readSettings(name); err != nil || s.Release != "v2.4.0" || s.Commit != "def" || len(s.Root) != 1 {
		t.Errorf("%+v, %v", s, err)
	}
	if err := os.WriteFile(name, []byte(`{"comit": "abc"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettings(name); err == nil {
		t.Error("an unknown setting was accepted")
	}
}

func TestNewestRelease(t *testing.T) {
	refs := "a\trefs/tags/v2.9.0\nb\trefs/tags/v2.10.0\nc\trefs/tags/v3.0.0-rc1\nd\trefs/tags/other\n"
	if got := newestRelease(refs); got != "v2.10.0" {
		t.Errorf("got %q", got)
	}
}

func TestUsage(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	for _, args := range [][]string{{}, {"-check", "-latest"}, {"-check", "v1.0.0"}, {"a", "b"}, {"-other"}} {
		if err := run(args); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}
