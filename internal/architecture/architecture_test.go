package architecture

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/phsc84/safekit/guitest"
)

const module = "github.com/phsc84/mountsafe/"

// layers lists the packages of the program from bottom to top.
var layers = []string{
	"internal/restoresafe", "internal/winfsp", "internal/blocks", "internal/view",
	"internal/opening", "internal/screen", "internal/gui", "cmd",
}

// others aren't part of the program.
var others = []string{"internal/architecture", "internal/testdrive", "tools"}

func under(pkg, dir string) bool { return pkg == dir || strings.HasPrefix(pkg, dir+"/") }

func layerOf(pkg string) int {
	return slices.IndexFunc(layers, func(dir string) bool { return under(pkg, dir) })
}

// imports returns the imports of every package without those of its tests;
// paths in this module are relative to it.
var imports = sync.OnceValues(func() (map[string][]string, error) {
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}}|{{join .Imports ","}}`, module+"...").Output()
	pkgs := map[string][]string{}
	for line := range strings.Lines(string(out)) {
		path, list, _ := strings.Cut(strings.TrimSpace(line), "|")
		path = strings.TrimPrefix(path, module)
		pkgs[path] = nil
		for i := range strings.SplitSeq(list, ",") {
			pkgs[path] = append(pkgs[path], strings.TrimPrefix(i, module))
		}
	}
	return pkgs, err
})

func packages(t *testing.T) map[string][]string {
	t.Helper()
	pkgs, err := imports()
	if err != nil || len(pkgs) < 20 {
		t.Fatalf("go list found %d packages: %v", len(pkgs), err)
	}
	return pkgs
}

func TestLayers(t *testing.T) {
	for pkg, list := range packages(t) {
		if slices.ContainsFunc(others, func(o string) bool { return under(pkg, o) }) {
			continue
		}
		from := layerOf(pkg)
		if from < 0 {
			t.Errorf("%s is in no layer", pkg)
			continue
		}
		for _, i := range list {
			if slices.ContainsFunc(others, func(o string) bool { return under(i, o) }) {
				t.Errorf("%s imports %s, which isn't part of the program", pkg, i)
			}
			if layerOf(i) > from {
				t.Errorf("%s imports %s from a higher layer", pkg, i)
			}
		}
	}
}

// TestToolkit: only the window uses the toolkit, and what decides about its
// texts is plain Go.
func TestToolkit(t *testing.T) {
	for pkg, list := range packages(t) {
		for _, i := range list {
			if under(i, "github.com/phsc84/safekit") && pkg != "internal/gui" {
				t.Errorf("%s imports %s", pkg, i)
			}
			if pkg == "internal/screen" && (i == "unsafe" || i == "syscall" || under(i, "golang.org/x/sys")) {
				t.Errorf("%s imports %s", pkg, i)
			}
		}
	}
}

// TestProgramHasNoTestCode: what RestoreSafe needs to make backups is copied
// for the tests only.
func TestProgramHasNoTestCode(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", module+"cmd/mountsafe").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"testing", "net/http", module + "internal/restoresafe/testutil", module + "internal/restoresafe/format/setwriter", module + "internal/restoresafe/workflow/backup", module + "internal/restoresafe/workflow/restore"} {
		if slices.Contains(strings.Fields(string(out)), bad) {
			t.Errorf("the program contains %s", bad)
		}
	}
}

// TestPointerArguments checks every call that passes a Go pointer to Windows.
func TestPointerArguments(t *testing.T) { guitest.PointerArguments(t, filepath.Join("..", "..")) }
