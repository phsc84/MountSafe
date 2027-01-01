// Command sync keeps MountSafe's copy of RestoreSafe's code aligned with
// RestoreSafe (spec 8). See README.md.
package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	settingsFile = "restoresafe.json"
	theirModule  = "github.com/phsc84/restoresafe"
	copyDir      = "internal/restoresafe"
	ourCopy      = "github.com/phsc84/mountsafe/" + copyDir
)

// settings is restoresafe.json (README.md).
type settings struct {
	Repository string                 `json:"repository"`
	Release    string                 `json:"release"`
	Commit     string                 `json:"commit"`
	Root       []string               `json:"root"`
	Packages   []string               `json:"packages"`
	Files      map[string]string      `json:"files"`
	Replace    map[string][][2]string `json:"replace"`
	Drop       map[string][]string    `json:"drop"`
	Keep       map[string][]string    `json:"keep"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sync:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("sync", flag.ContinueOnError)
	check := flags.Bool("check", false, "compare the copy with the commit in "+settingsFile)
	latest := flags.Bool("latest", false, "look for a newer release of RestoreSafe")
	from := flags.String("from", "", "read this clone instead of GitHub")
	if err := flags.Parse(args); err != nil {
		return err
	}
	s, err := readSettings(settingsFile)
	if err != nil {
		return err
	}
	switch {
	case *latest && !*check && flags.NArg() == 0:
		return s.latest()
	case *check && !*latest && flags.NArg() == 0:
		want, _, err := s.fetch(*from, s.Commit)
		if err != nil {
			return err
		}
		return s.compare(".", want)
	case !*check && !*latest && flags.NArg() == 1:
		want, commit, err := s.fetch(*from, flags.Arg(0))
		if err != nil {
			return err
		}
		if err := s.write(".", want); err != nil {
			return err
		}
		s.Commit, s.Release = commit, ""
		if _, ok := parseRelease(flags.Arg(0)); ok {
			s.Release = flags.Arg(0)
		}
		fmt.Printf("copied %d files of RestoreSafe %s\n", len(want), commit)
		return s.save(settingsFile)
	}
	return errors.New("usage: sync [-from folder] <release or commit> | -check | -latest")
}

func readSettings(name string) (*settings, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	s := &settings{}
	if err := dec.Decode(s); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return s, nil
}

// save changes only the release and the commit, so the file keeps its form.
func (s *settings) save(name string) error {
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		for key, value := range map[string]string{"release": s.Release, "commit": s.Commit} {
			if strings.HasPrefix(line, `  "`+key+`":`) {
				lines[i] = `  "` + key + `": ` + strconv.Quote(value) + ","
			}
		}
	}
	return os.WriteFile(name, []byte(strings.Join(lines, "\n")), 0o644)
}

// fetch returns the files the copy consists of, by their place in this
// repository, and the full ID of the commit.
func (s *settings) fetch(from, revision string) (map[string][]byte, string, error) {
	if revision == "" {
		return nil, "", errors.New(settingsFile + " names no commit")
	}
	if from == "" {
		dir, err := os.MkdirTemp("", "mountsafe-sync-")
		if err != nil {
			return nil, "", err
		}
		defer os.RemoveAll(dir) //nolint:errcheck
		if _, err := git(dir, "init", "-q", "--bare"); err != nil {
			return nil, "", err
		}
		if _, err := git(dir, "fetch", "-q", "--depth=1", s.Repository, revision); err != nil {
			return nil, "", err
		}
		from, revision = dir, "FETCH_HEAD"
	}
	id, err := git(from, "rev-parse", "--verify", "-q", revision+"^{commit}")
	if err != nil {
		return nil, "", fmt.Errorf("RestoreSafe has no %s", revision)
	}
	commit := strings.TrimSpace(string(id))
	archive, err := git(from, "archive", "--format=tar", commit)
	if err != nil {
		return nil, "", err
	}
	theirs, err := untar(archive)
	if err != nil {
		return nil, "", err
	}
	ours, err := s.convert(theirs)
	return ours, commit, err
}

func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func untar(archive []byte) (map[string][]byte, error) {
	files := map[string][]byte{}
	r := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := r.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if files[h.Name], err = io.ReadAll(r); err != nil {
			return nil, err
		}
	}
}

// convert picks the files of the copy from RestoreSafe's tree and gives
// them their place, import paths and replacements.
func (s *settings) convert(theirs map[string][]byte) (map[string][]byte, error) {
	places := map[string]string{} // our path: RestoreSafe's
	for _, name := range s.Root {
		places[path.Join(copyDir, name)] = name
	}
	for _, pkg := range s.Packages {
		dir, found := "internal/"+pkg+"/", false
		for name := range theirs {
			if strings.HasPrefix(name, dir) {
				places[path.Join(copyDir, strings.TrimPrefix(name, "internal/"))] = name
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("RestoreSafe has no %s any more", dir)
		}
	}
	maps.Copy(places, s.Files)
	for _, name := range slices.Concat(slices.Collect(maps.Keys(s.Replace)), slices.Collect(maps.Keys(s.Drop)), slices.Collect(maps.Keys(s.Keep))) {
		if places[name] == "" {
			return nil, fmt.Errorf("%s: changes for %s, which isn't copied", settingsFile, name)
		}
	}
	ours := map[string][]byte{}
	for place, name := range places {
		content, ok := theirs[name]
		if !ok {
			return nil, fmt.Errorf("RestoreSafe has no %s any more", name)
		}
		for _, r := range s.Replace[place] {
			if n := bytes.Count(content, []byte(r[0])); n != 1 {
				return nil, fmt.Errorf("%s: %q occurs %d times, not once", name, r[0], n)
			}
			content = bytes.Replace(content, []byte(r[0]), []byte(r[1]), 1)
		}
		if path.Ext(name) == ".go" {
			var err error
			if s.Drop[place] != nil || s.Keep[place] != nil {
				if content, err = drop(content, s.Drop[place], s.Keep[place]); err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
			}
			if content, err = format.Source(imports(content)); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		ours[place] = content
	}
	return ours, nil
}

// imports gives the packages of RestoreSafe their place in this module.
func imports(content []byte) []byte {
	content = bytes.ReplaceAll(content, []byte(theirModule+"/internal/"), []byte(ourCopy+"/"))
	return bytes.ReplaceAll(content, []byte(`"`+theirModule+`"`), []byte(`"`+ourCopy+`"`))
}

// present lists the copied files that are there: everything in the folder
// of the copy, and the single files.
func (s *settings) present(root string) ([]string, error) {
	var found []string
	err := filepath.WalkDir(filepath.Join(root, copyDir), func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		found = append(found, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		return nil, err
	}
	for to := range s.Files {
		if _, err := os.Stat(filepath.Join(root, to)); err == nil {
			found = append(found, to)
		}
	}
	return found, nil
}

func (s *settings) compare(root string, want map[string][]byte) error {
	present, err := s.present(root)
	if err != nil {
		return err
	}
	var wrong []string
	for _, name := range present {
		if _, ok := want[name]; !ok {
			wrong = append(wrong, name+" isn't in RestoreSafe")
		}
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(root, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			wrong = append(wrong, name+" is missing")
		case err != nil:
			return err
		case !bytes.Equal(got, content):
			wrong = append(wrong, name+" differs")
		}
	}
	if len(wrong) > 0 {
		slices.Sort(wrong)
		return fmt.Errorf("the copy isn't RestoreSafe %s:\n  %s", s.Commit, strings.Join(wrong, "\n  "))
	}
	fmt.Printf("the %d copied files are those of RestoreSafe %s\n", len(want), s.Commit)
	return nil
}

func (s *settings) write(root string, want map[string][]byte) error {
	present, err := s.present(root)
	if err != nil {
		return err
	}
	for _, name := range present {
		if _, ok := want[name]; !ok {
			if err := os.Remove(filepath.Join(root, name)); err != nil {
				return err
			}
		}
	}
	for name, content := range want {
		to := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (s *settings) latest() error {
	out, err := git(".", "ls-remote", "--tags", "--refs", s.Repository)
	if err != nil {
		return err
	}
	newest := newestRelease(string(out))
	if newest == "" {
		return errors.New("RestoreSafe has no release")
	}
	have, _ := parseRelease(s.Release)
	there, _ := parseRelease(newest)
	if s.Release == "" || slices.Compare(have[:], there[:]) < 0 {
		if s.Release == "" {
			return fmt.Errorf("the copy is of commit %.7s, not of a release; the newest release is %s", s.Commit, newest)
		}
		return fmt.Errorf("RestoreSafe has %s, the copy is %s: run sync %s (spec 8.3)", newest, s.Release, newest)
	}
	fmt.Printf("the copy is the newest release, %s\n", s.Release)
	return nil
}

// newestRelease finds the highest version in the output of git ls-remote.
func newestRelease(refs string) string {
	newest, best := "", [3]int{-1}
	for line := range strings.Lines(refs) {
		_, tag, ok := strings.Cut(strings.TrimSpace(line), "refs/tags/")
		if !ok {
			continue
		}
		if v, ok := parseRelease(tag); ok && slices.Compare(v[:], best[:]) > 0 {
			newest, best = tag, v
		}
	}
	return newest
}

// parseRelease reads a tag such as v2.4.0; anything else is no release.
func parseRelease(tag string) (v [3]int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(tag, "v"), ".")
	if !strings.HasPrefix(tag, "v") || len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}
