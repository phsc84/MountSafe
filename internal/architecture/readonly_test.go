package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// changes are the functions that change files, folders or their attributes.
var changes = regexp.MustCompile(`^(os\.(Create|CreateTemp|WriteFile|Mkdir|MkdirAll|MkdirTemp|Remove|RemoveAll|Rename|Truncate|Chtimes|Chmod|Link|Symlink|OpenFile|CopyFS|OpenRoot)` +
	`|(windows|syscall)\.(CreateFile|CreateDirectory|DeleteFile|RemoveDirectory|MoveFile|MoveFileEx|SetFileAttributes|SetFileTime|SetFileInformationByHandle|SetEndOfFile|WriteFile|CreateHardLink|CreateSymbolicLink|DeviceIoControl|NtCreateFile))$`)

// harmless are functions that use one of them without changing anything,
// with the reason.
var harmless = map[string]string{
	"internal/blocks openPart":             "opens for reading, and only what exists",
	"internal/restoresafe/fsx ResolvePath": "opens without any access, only to learn the path",
	// These are linked in because a variable or an interface refers to them.
	// They write no content either.
	"internal/restoresafe/fsx Flusher.Finish":               "flushes a folder",
	"internal/restoresafe/fsx flushWhenFree":                "flushes an existing file",
	"internal/restoresafe/format/archive openForAttributes": "opens an existing file; its callers are unreachable",
	"internal/restoresafe/security/yubikey openForWrite":    "asks Windows whether a YubiKey may be opened",
}

var unreachable = regexp.MustCompile(`^(.+?\.go):\d+:\d+: unreachable func: (.+)$`)

// TestNothingWrites: no function that changes files can be reached from the
// program (spec 1.1). It looks for the calls in the source of every package
// of the program, and lets the tool deadcode say which functions are
// reachable.
func TestNothingWrites(t *testing.T) {
	root := filepath.Join("..", "..")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go %v: %v", args, err)
		}
		return string(out)
	}
	dead := map[string]bool{}
	for line := range strings.Lines(run("tool", "deadcode", "./cmd/mountsafe")) {
		if m := unreachable.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			dead[filepath.ToSlash(filepath.Dir(m[1]))+" "+m[2]] = true
		}
	}
	if len(dead) < 50 {
		t.Fatalf("deadcode names only %d functions", len(dead))
	}
	found := map[string]bool{}
	for file := range strings.Lines(run("list", "-deps", "-f", `{{if .Module}}{{if .Module.Main}}{{$d := .Dir}}{{range .GoFiles}}{{$d}}\{{.}}{{"\n"}}{{end}}{{end}}{{end}}`, "./cmd/mountsafe")) {
		file = strings.TrimSpace(file)
		if file == "" {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			t.Fatal(err)
		}
		dir, err := filepath.Rel(abs, filepath.Dir(file))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range parsed.Decls {
			name, isFunc := filepath.ToSlash(dir)+" (a variable)", false
			if f, ok := d.(*ast.FuncDecl); ok {
				name, isFunc = filepath.ToSlash(dir)+" "+funcName(f), true
			}
			ast.Inspect(d, func(n ast.Node) bool {
				s, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if x, ok := s.X.(*ast.Ident); ok && changes.MatchString(x.Name+"."+s.Sel.Name) {
					found[name] = true
					if harmless[name] == "" && !(isFunc && dead[name]) {
						t.Errorf("the program can reach %s, which uses %s.%s", name, x.Name, s.Sel.Name)
					}
				}
				return true
			})
		}
	}
	if len(found) < 10 {
		t.Errorf("only %d functions with such calls: does the test still see them?", len(found))
	}
	for name := range harmless {
		if !found[name] || dead[name] {
			t.Errorf("%s needs no exception", name)
		}
	}
}

func funcName(f *ast.FuncDecl) string {
	if f.Recv == nil {
		return f.Name.Name
	}
	r := f.Recv.List[0].Type
	if s, ok := r.(*ast.StarExpr); ok {
		r = s.X
	}
	if i, ok := r.(*ast.Ident); ok {
		return i.Name + "." + f.Name.Name
	}
	return f.Name.Name
}
